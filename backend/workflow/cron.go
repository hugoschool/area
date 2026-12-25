package workflow

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

const (
	cronSearchYears = 400
	cronStarBit     = uint64(1) << 63
)

var cronParser = cron.NewParser(
	cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
)

var cronMonthAliases = map[string]string{
	"jan": "1", "january": "1",
	"feb": "2", "february": "2",
	"mar": "3", "march": "3",
	"apr": "4", "april": "4",
	"may": "5",
	"jun": "6", "june": "6",
	"jul": "7", "july": "7",
	"aug": "8", "august": "8",
	"sep": "9", "september": "9",
	"oct": "10", "october": "10",
	"nov": "11", "november": "11",
	"dec": "12", "december": "12",
}

var cronWeekdayAliases = map[string]string{
	"sun": "0", "sunday": "0",
	"mon": "1", "monday": "1",
	"tue": "2", "tuesday": "2",
	"wed": "3", "wednesday": "3",
	"thu": "4", "thursday": "4",
	"fri": "5", "friday": "5",
	"sat": "6", "saturday": "6",
}

type CronSchedule struct {
	expression string
	schedule   cron.Schedule
}

// ParseCron parses a standard five-field cron expression evaluated in UTC.
func ParseCron(expression string) (*CronSchedule, error) {
	raw := strings.TrimSpace(expression)
	if raw == "" {
		return nil, fmt.Errorf("cron expression is empty")
	}
	spec, err := normalizeCronExpression(raw)
	if err != nil {
		return nil, err
	}

	parsed, err := cronParser.Parse("CRON_TZ=UTC " + spec)
	if err != nil {
		return nil, fmt.Errorf("invalid cron expression %q: %w", raw, err)
	}
	if specSchedule, ok := parsed.(*cron.SpecSchedule); ok {
		fields := strings.Fields(spec)
		if len(fields) == 5 {
			// robfig marks any wildcard item as a star; the previous parser
			// only treated fields beginning with "*" as wildcards. Keep that
			// behavior, including for wildcard steps and non-leading items.
			if strings.HasPrefix(fields[2], "*") {
				specSchedule.Dom |= cronStarBit
			} else {
				specSchedule.Dom &^= cronStarBit
			}
			if strings.HasPrefix(fields[4], "*") {
				specSchedule.Dow |= cronStarBit
			} else {
				specSchedule.Dow &^= cronStarBit
			}
		}
	}
	schedule := &CronSchedule{expression: raw, schedule: parsed}
	// robfig's parser accepts schedules that can never match a date (such as
	// February 31), so validate over the same 400-year horizon as Next.
	if _, ok := schedule.Next(time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)); !ok {
		return nil, fmt.Errorf("cron expression %q never matches a date", raw)
	}
	return schedule, nil
}

func normalizeCronExpression(raw string) (string, error) {
	if strings.HasPrefix(raw, "@") {
		if strings.HasPrefix(strings.ToLower(raw), "@every") {
			return "", fmt.Errorf("unknown cron macro %q", raw)
		}
		// robfig descriptors are lower-case; preserve the historical
		// case-insensitive macro handling.
		return strings.ToLower(raw), nil
	}

	fields := strings.Fields(raw)
	if len(fields) != 5 {
		return "", fmt.Errorf("cron expression must have 5 fields, got %d", len(fields))
	}
	for _, field := range fields {
		if err := validateCronField(field); err != nil {
			return "", err
		}
	}
	fields[3] = normalizeCronField(fields[3], cronMonthAliases, false)
	fields[4] = normalizeCronField(fields[4], cronWeekdayAliases, true)
	return strings.Join(fields, " "), nil
}

func validateCronField(field string) error {
	if strings.ContainsAny(field, "?+") {
		return fmt.Errorf("invalid cron field %q", field)
	}
	for _, part := range strings.Split(field, ",") {
		if part == "" {
			return fmt.Errorf("invalid cron field %q: empty list item", field)
		}
		base := part
		if slash := strings.IndexByte(part, '/'); slash >= 0 {
			base = part[:slash]
		}
		if strings.Contains(base, "-") {
			for _, endpoint := range strings.Split(base, "-") {
				if strings.Contains(endpoint, "*") {
					return fmt.Errorf("invalid cron field %q: wildcard in range", field)
				}
			}
		}
	}
	return nil
}

// normalizeCronField rewrites aliases in base values and ranges, never in step
// expressions, and expands weekday forms that rely on Sunday-as-7 or the old
// N/step range extension to explicit values compatible with robfig's 0-6
// weekday bounds.
func normalizeCronField(field string, aliases map[string]string, weekday bool) string {
	items := strings.Split(field, ",")
	for index, item := range items {
		items[index] = normalizeCronItem(item, aliases, weekday)
	}
	return strings.Join(items, ",")
}

func normalizeCronItem(item string, aliases map[string]string, weekday bool) string {
	base := item
	step := ""
	hasStep := false
	if strings.Contains(item, "/") {
		if strings.Count(item, "/") != 1 {
			return item
		}
		slash := strings.IndexByte(item, '/')
		base = item[:slash]
		step = item[slash+1:]
		hasStep = true
	}
	parts := strings.Split(base, "-")
	if len(parts) > 2 {
		return item
	}
	for index, part := range parts {
		if value, ok := aliases[strings.ToLower(part)]; ok {
			parts[index] = value
		}
	}

	if weekday {
		if expanded, ok := expandCronWeekday(parts, step, hasStep); ok {
			return expanded
		}
	}
	if hasStep {
		return strings.Join(parts, "-") + "/" + step
	}
	return strings.Join(parts, "-")
}

func expandCronWeekday(parts []string, step string, hasStep bool) (string, bool) {
	switch len(parts) {
	case 1:
		if parts[0] == "*" {
			return "", false
		}
		value, ok := parseCronSmallInt(parts[0])
		if !ok || value < 0 || value > 7 {
			return "", false
		}
		if hasStep {
			return expandCronWeekdayRange(value, step, true)
		}
		if value == 7 {
			return "0", true
		}
	case 2:
		start, okStart := parseCronSmallInt(parts[0])
		end, okEnd := parseCronSmallInt(parts[1])
		if !okStart || !okEnd || start < 0 || end > 7 || start > end {
			return "", false
		}
		if end == 7 {
			return expandCronWeekdayRange(start, step, hasStep)
		}
	}
	return "", false
}

func expandCronWeekdayRange(start int, step string, hasStep bool) (string, bool) {
	stepValue := 1
	if hasStep {
		parsed, ok := parseCronPositiveStep(step)
		if !ok {
			return "", false
		}
		stepValue = parsed
	}
	values := make([]string, 0, 8)
	for value := start; value <= 7; {
		normalized := value
		if normalized == 7 {
			normalized = 0
		}
		values = append(values, strconv.Itoa(normalized))
		if stepValue > 7-value {
			break
		}
		value += stepValue
	}
	return strings.Join(values, ","), true
}

func parseCronSmallInt(token string) (int, bool) {
	if !isCronDigits(token) {
		return 0, false
	}
	value, err := strconv.Atoi(token)
	if err != nil {
		return 0, false
	}
	return value, true
}

func parseCronPositiveStep(token string) (int, bool) {
	value, ok := parseCronSmallInt(token)
	if !ok || value <= 0 {
		return 0, false
	}
	return value, true
}

func isCronDigit(value byte) bool {
	return value >= '0' && value <= '9'
}

func isCronDigits(token string) bool {
	if token == "" {
		return false
	}
	for index := 0; index < len(token); index++ {
		if !isCronDigit(token[index]) {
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
	if s == nil || s.schedule == nil {
		return time.Time{}, false
	}
	after = after.UTC()
	candidate := after.Truncate(time.Minute).Add(time.Minute)
	limitYear := candidate.Year() + cronSearchYears
	cursor := after
	for cursor.Year() <= limitYear {
		next := s.schedule.Next(cursor)
		if next.IsZero() {
			// robfig searches five years per call; continue from the end of
			// that window without changing the cumulative horizon.
			nextCursor := cursor.AddDate(5, 0, 0)
			if !nextCursor.After(cursor) {
				return time.Time{}, false
			}
			cursor = nextCursor
			continue
		}
		if next.Year() > limitYear {
			return time.Time{}, false
		}
		return next.UTC(), true
	}
	return time.Time{}, false
}
