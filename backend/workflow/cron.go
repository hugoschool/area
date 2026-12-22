package workflow

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const cronSearchYears = 400

var cronMacros = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

var cronMonthNames = map[string]int{
	"JAN": 1, "JANUARY": 1,
	"FEB": 2, "FEBRUARY": 2,
	"MAR": 3, "MARCH": 3,
	"APR": 4, "APRIL": 4,
	"MAY": 5,
	"JUN": 6, "JUNE": 6,
	"JUL": 7, "JULY": 7,
	"AUG": 8, "AUGUST": 8,
	"SEP": 9, "SEPTEMBER": 9,
	"OCT": 10, "OCTOBER": 10,
	"NOV": 11, "NOVEMBER": 11,
	"DEC": 12, "DECEMBER": 12,
}

var cronWeekdayNames = map[string]int{
	"SUN": 0, "SUNDAY": 0,
	"MON": 1, "MONDAY": 1,
	"TUE": 2, "TUESDAY": 2,
	"WED": 3, "WEDNESDAY": 3,
	"THU": 4, "THURSDAY": 4,
	"FRI": 5, "FRIDAY": 5,
	"SAT": 6, "SATURDAY": 6,
}

type CronSchedule struct {
	expression string
	minutes    []int
	hours      []int
	days       [32]bool
	months     [13]bool
	weekdays   [7]bool
	domStar    bool
	dowStar    bool
}

type cronFieldSpec struct {
	name      string
	min       int
	max       int
	aliases   map[string]int
	normalize func(int) int
}

// ParseCron parses a standard five-field cron expression evaluated in UTC.
func ParseCron(expression string) (*CronSchedule, error) {
	raw := strings.TrimSpace(expression)
	if raw == "" {
		return nil, fmt.Errorf("cron expression is empty")
	}
	expanded := raw
	if strings.HasPrefix(raw, "@") {
		macro, ok := cronMacros[strings.ToLower(raw)]
		if !ok {
			return nil, fmt.Errorf("unknown cron macro %q", raw)
		}
		expanded = macro
	}

	fields := strings.Fields(expanded)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron expression must have 5 fields, got %d", len(fields))
	}

	minutes, _, err := parseCronField(fields[0], cronFieldSpec{name: "minute", min: 0, max: 59})
	if err != nil {
		return nil, err
	}
	hours, _, err := parseCronField(fields[1], cronFieldSpec{name: "hour", min: 0, max: 23})
	if err != nil {
		return nil, err
	}
	days, domStar, err := parseCronField(fields[2], cronFieldSpec{name: "day of month", min: 1, max: 31})
	if err != nil {
		return nil, err
	}
	months, _, err := parseCronField(fields[3], cronFieldSpec{name: "month", min: 1, max: 12, aliases: cronMonthNames})
	if err != nil {
		return nil, err
	}
	weekdays, dowStar, err := parseCronField(fields[4], cronFieldSpec{
		name:      "day of week",
		min:       0,
		max:       7,
		aliases:   cronWeekdayNames,
		normalize: normalizeWeekday,
	})
	if err != nil {
		return nil, err
	}

	schedule := &CronSchedule{
		expression: raw,
		minutes:    minutes,
		hours:      hours,
		domStar:    domStar,
		dowStar:    dowStar,
	}
	for _, day := range days {
		schedule.days[day] = true
	}
	for _, month := range months {
		schedule.months[month] = true
	}
	for _, weekday := range weekdays {
		schedule.weekdays[weekday] = true
	}

	if _, ok := schedule.Next(time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)); !ok {
		return nil, fmt.Errorf("cron expression %q never matches a date", raw)
	}
	return schedule, nil
}

func normalizeWeekday(value int) int {
	if value == 7 {
		return 0
	}
	return value
}

func parseCronField(raw string, spec cronFieldSpec) ([]int, bool, error) {
	values, err := parseCronFieldValues(raw, spec)
	if err != nil {
		return nil, false, fmt.Errorf("invalid %s field %q: %w", spec.name, raw, err)
	}
	return values, strings.HasPrefix(raw, "*"), nil
}

func parseCronFieldValues(raw string, spec cronFieldSpec) ([]int, error) {
	seen := make(map[int]bool, spec.max-spec.min+1)
	for _, part := range strings.Split(raw, ",") {
		if part == "" {
			return nil, fmt.Errorf("empty list item")
		}
		values, err := parseCronPart(part, spec)
		if err != nil {
			return nil, err
		}
		for _, value := range values {
			if spec.normalize != nil {
				value = spec.normalize(value)
			}
			seen[value] = true
		}
	}

	out := make([]int, 0, len(seen))
	for value := range seen {
		out = append(out, value)
	}
	sort.Ints(out)
	return out, nil
}

func parseCronPart(part string, spec cronFieldSpec) ([]int, error) {
	base := part
	step := 1
	hasStep := false
	if strings.Contains(part, "/") {
		pieces := strings.Split(part, "/")
		if len(pieces) != 2 || pieces[0] == "" || pieces[1] == "" {
			return nil, fmt.Errorf("invalid step syntax %q", part)
		}
		base = pieces[0]
		if !isCronDigits(pieces[1]) {
			return nil, fmt.Errorf("invalid step %q", pieces[1])
		}
		parsed, err := strconv.Atoi(pieces[1])
		if err != nil || parsed <= 0 {
			return nil, fmt.Errorf("step must be a positive integer")
		}
		step = parsed
		hasStep = true
	}
	if base == "" {
		return nil, fmt.Errorf("missing value")
	}

	var start, end int
	switch {
	case base == "*":
		start, end = spec.min, spec.max
	case strings.Contains(base, "-"):
		pieces := strings.Split(base, "-")
		if len(pieces) != 2 || pieces[0] == "" || pieces[1] == "" {
			return nil, fmt.Errorf("invalid range %q", base)
		}
		var err error
		start, err = parseCronValue(pieces[0], spec)
		if err != nil {
			return nil, err
		}
		end, err = parseCronValue(pieces[1], spec)
		if err != nil {
			return nil, err
		}
		if start > end {
			return nil, fmt.Errorf("range %q starts after it ends", base)
		}
	default:
		value, err := parseCronValue(base, spec)
		if err != nil {
			return nil, err
		}
		start = value
		end = value
		if hasStep {
			end = spec.max
		}
	}

	values := make([]int, 0)
	for value := start; value <= end; {
		values = append(values, value)
		if step > end-value {
			break
		}
		value += step
	}
	return values, nil
}

func parseCronValue(token string, spec cronFieldSpec) (int, error) {
	if token == "" {
		return 0, fmt.Errorf("empty value")
	}
	if value, ok := spec.aliases[strings.ToUpper(token)]; ok {
		return value, nil
	}
	if !isCronDigits(token) {
		return 0, fmt.Errorf("invalid value %q", token)
	}
	value, err := strconv.Atoi(token)
	if err != nil {
		return 0, fmt.Errorf("invalid value %q", token)
	}
	if value < spec.min || value > spec.max {
		return 0, fmt.Errorf("value %d is outside %d-%d", value, spec.min, spec.max)
	}
	return value, nil
}

func isCronDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func (s *CronSchedule) String() string {
	return s.expression
}

// Next returns the first matching minute strictly after after.
func (s *CronSchedule) Next(after time.Time) (time.Time, bool) {
	candidate := after.UTC().Truncate(time.Minute).Add(time.Minute)
	limitYear := candidate.Year() + cronSearchYears
	date := time.Date(candidate.Year(), candidate.Month(), candidate.Day(), 0, 0, 0, 0, time.UTC)

	for date.Year() <= limitYear {
		if !s.months[int(date.Month())] {
			date = time.Date(date.Year(), date.Month()+1, 1, 0, 0, 0, 0, time.UTC)
			continue
		}
		if !s.matchesDay(date) {
			date = date.AddDate(0, 0, 1)
			continue
		}

		startHour, startMinute := 0, 0
		if date.Year() == candidate.Year() && date.Month() == candidate.Month() && date.Day() == candidate.Day() {
			startHour = candidate.Hour()
			startMinute = candidate.Minute()
		}
		for _, hour := range s.hours {
			if hour < startHour {
				continue
			}
			for _, minute := range s.minutes {
				if hour == startHour && minute < startMinute {
					continue
				}
				return time.Date(date.Year(), date.Month(), date.Day(), hour, minute, 0, 0, time.UTC), true
			}
		}
		date = date.AddDate(0, 0, 1)
	}
	return time.Time{}, false
}

func (s *CronSchedule) matchesDay(date time.Time) bool {
	dom := s.days[date.Day()]
	dow := s.weekdays[int(date.Weekday())]
	if s.domStar || s.dowStar {
		return dom && dow
	}
	return dom || dow
}
