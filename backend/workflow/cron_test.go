package workflow_test

import (
	"testing"
	"time"

	"github.com/hugoschool/area/backend/workflow"
)

func mustParseCron(t *testing.T, expression string) *workflow.CronSchedule {
	t.Helper()
	schedule, err := workflow.ParseCron(expression)
	if err != nil {
		t.Fatalf("parse cron %q: %v", expression, err)
	}
	return schedule
}

func utcTime(year int, month time.Month, day, hour, minute, second int) time.Time {
	return time.Date(year, month, day, hour, minute, second, 0, time.UTC)
}

func TestCronNext(t *testing.T) {
	cases := []struct {
		name       string
		expression string
		after      time.Time
		want       time.Time
	}{
		{
			name:       "every minute",
			expression: "* * * * *",
			after:      utcTime(2024, time.January, 1, 12, 34, 0),
			want:       utcTime(2024, time.January, 1, 12, 35, 0),
		},
		{
			name:       "strictly after current minute",
			expression: "* * * * *",
			after:      utcTime(2024, time.January, 1, 12, 34, 59),
			want:       utcTime(2024, time.January, 1, 12, 35, 0),
		},
		{
			name:       "minute step",
			expression: "*/15 * * * *",
			after:      utcTime(2024, time.January, 1, 12, 7, 30),
			want:       utcTime(2024, time.January, 1, 12, 15, 0),
		},
		{
			name:       "unsorted list",
			expression: "0 12,6 * * *",
			after:      utcTime(2024, time.January, 1, 7, 0, 0),
			want:       utcTime(2024, time.January, 1, 12, 0, 0),
		},
		{
			name:       "hour range step",
			expression: "0 8-12/2 * * *",
			after:      utcTime(2024, time.January, 1, 8, 0, 0),
			want:       utcTime(2024, time.January, 1, 10, 0, 0),
		},
		{
			name:       "single value with step",
			expression: "5/15 * * * *",
			after:      utcTime(2024, time.January, 1, 12, 5, 0),
			want:       utcTime(2024, time.January, 1, 12, 20, 0),
		},
		{
			name:       "weekday range names",
			expression: "0 9 * * mon-fri",
			after:      utcTime(2024, time.January, 6, 10, 0, 0),
			want:       utcTime(2024, time.January, 8, 9, 0, 0),
		},
		{
			name:       "sunday as seven",
			expression: "0 0 * * 7",
			after:      utcTime(2024, time.January, 1, 0, 0, 0),
			want:       utcTime(2024, time.January, 7, 0, 0, 0),
		},
		{
			name:       "day of month or weekday",
			expression: "30 4 1,15 * 5",
			after:      utcTime(2024, time.March, 1, 5, 0, 0),
			want:       utcTime(2024, time.March, 8, 4, 30, 0),
		},
		{
			name:       "day of month and weekday with star step",
			expression: "0 9 */2 * 1",
			after:      utcTime(2024, time.January, 1, 8, 56, 0),
			want:       utcTime(2024, time.January, 1, 9, 0, 0),
		},
		{
			name:       "leap day",
			expression: "0 0 29 2 *",
			after:      utcTime(2024, time.March, 1, 0, 0, 0),
			want:       utcTime(2028, time.February, 29, 0, 0, 0),
		},
		{
			name:       "month names",
			expression: "15 10 * JAN-MAR *",
			after:      utcTime(2024, time.March, 31, 11, 0, 0),
			want:       utcTime(2025, time.January, 1, 10, 15, 0),
		},
		{
			name:       "hourly macro",
			expression: "@hourly",
			after:      utcTime(2024, time.January, 1, 12, 34, 30),
			want:       utcTime(2024, time.January, 1, 13, 0, 0),
		},
		{
			name:       "daily macro case insensitive",
			expression: "@DAILY",
			after:      utcTime(2024, time.January, 1, 12, 34, 30),
			want:       utcTime(2024, time.January, 2, 0, 0, 0),
		},
		{
			name:       "day step",
			expression: "0 0 */10 * *",
			after:      utcTime(2024, time.January, 1, 0, 0, 0),
			want:       utcTime(2024, time.January, 11, 0, 0, 0),
		},
		{
			name:       "month full names",
			expression: "15 10 * JANUARY-MARCH *",
			after:      utcTime(2024, time.February, 29, 11, 0, 0),
			want:       utcTime(2024, time.March, 1, 10, 15, 0),
		},
		{
			name:       "weekday full names",
			expression: "0 9 * * MONDAY-FRIDAY",
			after:      utcTime(2024, time.January, 6, 10, 0, 0),
			want:       utcTime(2024, time.January, 8, 9, 0, 0),
		},
		{
			name:       "sunday as seven in range",
			expression: "0 0 * * 5-7",
			after:      utcTime(2024, time.January, 6, 0, 0, 0),
			want:       utcTime(2024, time.January, 7, 0, 0, 0),
		},
		{
			name:       "day of month step with weekday uses and",
			expression: "0 9 */2 * 1",
			after:      utcTime(2024, time.January, 8, 8, 0, 0),
			want:       utcTime(2024, time.January, 15, 9, 0, 0),
		},
		{
			name:       "weekday step with day of month uses and",
			expression: "0 9 1 * */2",
			after:      utcTime(2024, time.January, 1, 8, 0, 0),
			want:       utcTime(2024, time.February, 1, 9, 0, 0),
		},
		{
			name:       "weekday single value step includes sunday",
			expression: "0 9 * * 1/2",
			after:      utcTime(2024, time.January, 5, 10, 0, 0),
			want:       utcTime(2024, time.January, 7, 9, 0, 0),
		},
		{
			name:       "weekday single value step one is daily",
			expression: "0 9 * * 1/1",
			after:      utcTime(2024, time.January, 6, 10, 0, 0),
			want:       utcTime(2024, time.January, 7, 9, 0, 0),
		},
		{
			name:       "weekday single value step with alias",
			expression: "0 9 * * MON/2",
			after:      utcTime(2024, time.January, 5, 10, 0, 0),
			want:       utcTime(2024, time.January, 7, 9, 0, 0),
		},
		{
			name:       "weekday three single value step",
			expression: "0 9 * * 3/2",
			after:      utcTime(2024, time.January, 5, 10, 0, 0),
			want:       utcTime(2024, time.January, 7, 9, 0, 0),
		},
		{
			name:       "sparse month day weekday",
			expression: "0 0 */30 2 1",
			after:      utcTime(2000, time.January, 1, 0, 0, 0),
			want:       utcTime(2010, time.February, 1, 0, 0, 0),
		},
		{
			name:       "non-leading day wildcard uses or",
			expression: "0 0 1,* * 5",
			after:      utcTime(2024, time.January, 1, 12, 0, 0),
			want:       utcTime(2024, time.January, 2, 0, 0, 0),
		},
		{
			name:       "non-leading weekday wildcard uses or",
			expression: "0 0 1 * 5,*",
			after:      utcTime(2024, time.January, 1, 12, 0, 0),
			want:       utcTime(2024, time.January, 2, 0, 0, 0),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			schedule := mustParseCron(t, tc.expression)
			got, ok := schedule.Next(tc.after)
			if !ok {
				t.Fatalf("expected next run after %s", tc.after)
			}
			if !got.Equal(tc.want) {
				t.Fatalf("next = %s, want %s", got.UTC().Format(time.RFC3339), tc.want.Format(time.RFC3339))
			}
		})
	}
}

func TestCronNextUsesUTC(t *testing.T) {
	schedule := mustParseCron(t, "0 8 * * *")
	after := time.Date(2024, time.January, 1, 9, 0, 0, 0, time.FixedZone("UTC+2", 2*60*60))
	got, ok := schedule.Next(after)
	if !ok {
		t.Fatal("expected next run")
	}
	want := utcTime(2024, time.January, 1, 8, 0, 0)
	if !got.Equal(want) || got.Location() != time.UTC {
		t.Fatalf("next = %s (%s), want %s (UTC)", got, got.Location(), want)
	}
}

func TestParseCronString(t *testing.T) {
	schedule := mustParseCron(t, "  @hourly  ")
	if schedule.String() != "@hourly" {
		t.Fatalf("String = %q, want @hourly", schedule.String())
	}
}

func TestParseCronRejectsInvalidExpressions(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"* * * *",
		"* * * * * *",
		"60 * * * *",
		"* 24 * * *",
		"* * 0 * *",
		"* * 32 * *",
		"* * * 13 *",
		"* * * * 8",
		"*/0 * * * *",
		"*/x * * * *",
		"/5 * * * *",
		"1/0 * * * *",
		"*/2/3 * * * *",
		"5-1 * * * *",
		"1-2-3 * * * *",
		"1,,2 * * * *",
		"MON * * * *",
		"0 0 * * SOMETHING",
		"0 0 31 2 *",
		"0 0 30 2 *",
		"0 0 * JAN1 *",
		"* * * * ?",
		"0 9 * */JAN *",
		"0 9 * * */MON",
		"0 9 * JAN/MAY *",
		"0 9 * * 1/",
		"*-5 * * * *",
		"5-* * * * *",
		"0 0 *-5 * *",
		"0 0 5-* * *",
		"0 0 * * *-5/2",
		"0 0 * * 5-*",
		"@unknown",
		"@every 5m",
	}
	for _, expression := range cases {
		t.Run(expression, func(t *testing.T) {
			if _, err := workflow.ParseCron(expression); err == nil {
				t.Fatalf("expected %q to be rejected", expression)
			}
		})
	}
}
