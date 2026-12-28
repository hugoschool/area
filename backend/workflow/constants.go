// Package workflow contains the workflow model, validation, execution engine
// and persistence services.
package workflow

const (
	KindAction    = "action"
	KindCondition = "condition"
	KindReaction  = "reaction"

	BranchNone  = ""
	BranchTrue  = "true"
	BranchFalse = "false"

	SourceWebhook = "webhook"
	SourceTimer   = "timer"
	SourceRSS     = "rss"
	SourceManual  = "manual"
	SourceGitHub  = "github"
	SourceDiscord = "discord"

	TriggerWebhook = "webhook"
	TriggerTimer   = "timer"
	TriggerRSS     = "rss"
	TriggerEvent   = "event"

	ParamString  = "string"
	ParamText    = "text"
	ParamNumber  = "number"
	ParamBoolean = "boolean"
	ParamSelect  = "select"
	ParamURL     = "url"
	ParamJSON    = "json"

	ParamFormatCron = "cron"

	PublishString  = "string"
	PublishNumber  = "number"
	PublishBoolean = "boolean"
	PublishObject  = "object"
	PublishArray   = "array"
	PublishAny     = "any"

	TriggerRef = "trigger"
)
