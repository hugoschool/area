package workflow

import (
	"sort"
)

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type Param struct {
	Key         string   `json:"key"`
	Label       string   `json:"label,omitempty"`
	Type        string   `json:"type"`
	Format      string   `json:"format,omitempty"`
	Required    bool     `json:"required"`
	Default     any      `json:"default,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	Options     []Option `json:"options,omitempty"`
	Description string   `json:"description,omitempty"`
	Secret      bool     `json:"secret,omitempty"`
}

type Publish struct {
	Key         string `json:"key"`
	Label       string `json:"label,omitempty"`
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
}

type ActionDefinition struct {
	Service         string    `json:"service"`
	Name            string    `json:"name"`
	DisplayName     string    `json:"display_name"`
	Description     string    `json:"description,omitempty"`
	Trigger         string    `json:"trigger"`
	Params          []Param   `json:"params"`
	Publishes       []Publish `json:"publishes"`
	RequiresAccount bool      `json:"requires_account"`
}

type ReactionDefinition struct {
	Service         string    `json:"service"`
	Name            string    `json:"name"`
	DisplayName     string    `json:"display_name"`
	Description     string    `json:"description,omitempty"`
	Params          []Param   `json:"params"`
	Publishes       []Publish `json:"publishes"`
	RequiresAccount bool      `json:"requires_account"`
}

type ConditionDefinition struct {
	Service     string    `json:"service"`
	Name        string    `json:"name"`
	DisplayName string    `json:"display_name"`
	Description string    `json:"description,omitempty"`
	Params      []Param   `json:"params"`
	Publishes   []Publish `json:"publishes"`
}

type Catalog struct {
	actions            map[string]ActionDefinition
	conditions         map[string]ConditionDefinition
	reactions          map[string]ReactionDefinition
	actionWebhooks     map[string]WebhookHandler
	actionEventFns     map[string]ProviderEventHandler
	webhookLifecycles  map[string]ProviderWebhookLifecycle
	webhookReceivers   map[string]ProviderWebhookReceiver
	eventSources       map[string]ProviderEventSource
	nodeValidators     map[string]ProviderNodeValidator
	accountRefreshers  map[string]AccountTokenRefresher
	accountUnlinkHooks map[string]AccountUnlinkHook
	conditionFns       map[string]ConditionHandler
	reactionFns        map[string]ReactionHandler
}

func NewCatalog() *Catalog {
	return &Catalog{
		actions:            make(map[string]ActionDefinition),
		conditions:         make(map[string]ConditionDefinition),
		reactions:          make(map[string]ReactionDefinition),
		actionWebhooks:     make(map[string]WebhookHandler),
		actionEventFns:     make(map[string]ProviderEventHandler),
		webhookLifecycles:  make(map[string]ProviderWebhookLifecycle),
		webhookReceivers:   make(map[string]ProviderWebhookReceiver),
		eventSources:       make(map[string]ProviderEventSource),
		nodeValidators:     make(map[string]ProviderNodeValidator),
		accountRefreshers:  make(map[string]AccountTokenRefresher),
		accountUnlinkHooks: make(map[string]AccountUnlinkHook),
		conditionFns:       make(map[string]ConditionHandler),
		reactionFns:        make(map[string]ReactionHandler),
	}
}

func capabilityKey(service, name string) string {
	return service + "/" + name
}

func (c *Catalog) RegisterAction(def ActionDefinition) error {
	if err := validateCapability(def.Service, def.Name, def.DisplayName, def.Params, def.Publishes); err != nil {
		return err
	}
	if def.Trigger != TriggerWebhook && def.Trigger != TriggerTimer && def.Trigger != TriggerRSS && def.Trigger != TriggerEvent {
		return invalid("action %q has unknown trigger %q", capabilityKey(def.Service, def.Name), def.Trigger)
	}

	key := capabilityKey(def.Service, def.Name)
	if _, exists := c.actions[key]; exists {
		return invalid("action %q is already registered", key)
	}
	c.actions[key] = def
	return nil
}

func (c *Catalog) RegisterReaction(def ReactionDefinition, handler ReactionHandler) error {
	if handler == nil {
		return invalid("reaction %q has no handler", capabilityKey(def.Service, def.Name))
	}
	if err := validateCapability(def.Service, def.Name, def.DisplayName, def.Params, def.Publishes); err != nil {
		return err
	}

	key := capabilityKey(def.Service, def.Name)
	if _, exists := c.reactions[key]; exists {
		return invalid("reaction %q is already registered", key)
	}
	if _, exists := c.reactionFns[key]; exists {
		return invalid("reaction handler %q is already registered", key)
	}
	c.reactions[key] = def
	c.reactionFns[key] = handler
	return nil
}

func (c *Catalog) RegisterCondition(def ConditionDefinition, handler ConditionHandler) error {
	if handler == nil {
		return invalid("condition %q has no handler", capabilityKey(def.Service, def.Name))
	}
	if err := validateCapability(def.Service, def.Name, def.DisplayName, def.Params, def.Publishes); err != nil {
		return err
	}

	key := capabilityKey(def.Service, def.Name)
	if _, exists := c.conditions[key]; exists {
		return invalid("condition %q is already registered", key)
	}
	if _, exists := c.conditionFns[key]; exists {
		return invalid("condition handler %q is already registered", key)
	}
	c.conditions[key] = def
	c.conditionFns[key] = handler
	return nil
}

func (c *Catalog) Action(service, name string) (ActionDefinition, bool) {
	def, ok := c.actions[capabilityKey(service, name)]
	return def, ok
}

func (c *Catalog) Reaction(service, name string) (ReactionDefinition, bool) {
	def, ok := c.reactions[capabilityKey(service, name)]
	return def, ok
}

func (c *Catalog) Condition(service, name string) (ConditionDefinition, bool) {
	def, ok := c.conditions[capabilityKey(service, name)]
	return def, ok
}

func (c *Catalog) ConditionHandler(service, name string) (ConditionHandler, bool) {
	handler, ok := c.conditionFns[capabilityKey(service, name)]
	return handler, ok
}

func (c *Catalog) ReactionHandler(service, name string) (ReactionHandler, bool) {
	handler, ok := c.reactionFns[capabilityKey(service, name)]
	return handler, ok
}

// RegisterActionWebhookHandler attaches provider-specific webhook handling to
// an already registered TriggerWebhook action.
func (c *Catalog) RegisterActionWebhookHandler(service, name string, handler WebhookHandler) error {
	key := capabilityKey(service, name)
	def, ok := c.actions[key]
	if !ok {
		return invalid("action %q is not registered", key)
	}
	if def.Trigger != TriggerWebhook {
		return invalid("action %q is not a webhook trigger", key)
	}
	if handler == nil {
		return invalid("webhook action %q has no handler", key)
	}
	if _, exists := c.actionWebhooks[key]; exists {
		return invalid("webhook handler %q is already registered", key)
	}
	c.actionWebhooks[key] = handler
	return nil
}

func (c *Catalog) ActionWebhookHandler(service, name string) (WebhookHandler, bool) {
	handler, ok := c.actionWebhooks[capabilityKey(service, name)]
	return handler, ok
}

// RegisterActionEventHandler attaches provider event filtering to an already
// registered TriggerEvent action.
func (c *Catalog) RegisterActionEventHandler(service, name string, handler ProviderEventHandler) error {
	key := capabilityKey(service, name)
	def, ok := c.actions[key]
	if !ok {
		return invalid("action %q is not registered", key)
	}
	if def.Trigger != TriggerEvent {
		return invalid("action %q is not an event trigger", key)
	}
	if handler == nil {
		return invalid("event action %q has no handler", key)
	}
	if _, exists := c.actionEventFns[key]; exists {
		return invalid("event handler %q is already registered", key)
	}
	c.actionEventFns[key] = handler
	return nil
}

func (c *Catalog) ActionEventHandler(service, name string) (ProviderEventHandler, bool) {
	handler, ok := c.actionEventFns[capabilityKey(service, name)]
	return handler, ok
}

func (c *Catalog) RegisterProviderEventSource(source ProviderEventSource) error {
	if source == nil {
		return invalid("event source is nil")
	}
	provider := source.Provider()
	if provider == "" {
		return invalid("event source has an empty provider")
	}
	if _, exists := c.eventSources[provider]; exists {
		return invalid("event source %q is already registered", provider)
	}
	c.eventSources[provider] = source
	return nil
}

func (c *Catalog) ProviderEventSources() []ProviderEventSource {
	list := make([]ProviderEventSource, 0, len(c.eventSources))
	for _, source := range c.eventSources {
		list = append(list, source)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Provider() < list[j].Provider()
	})
	return list
}

func (c *Catalog) RegisterProviderNodeValidator(service string, validator ProviderNodeValidator) error {
	if service == "" {
		return invalid("node validator has an empty service")
	}
	if validator == nil {
		return invalid("node validator %q has no implementation", service)
	}
	if _, exists := c.nodeValidators[service]; exists {
		return invalid("node validator %q is already registered", service)
	}
	c.nodeValidators[service] = validator
	return nil
}

func (c *Catalog) ProviderNodeValidator(service string) (ProviderNodeValidator, bool) {
	validator, ok := c.nodeValidators[service]
	return validator, ok
}

func (c *Catalog) RegisterAccountTokenRefresher(service string, refresher AccountTokenRefresher) error {
	if service == "" {
		return invalid("account refresher has an empty service")
	}
	if refresher == nil {
		return invalid("account refresher %q has no implementation", service)
	}
	if _, exists := c.accountRefreshers[service]; exists {
		return invalid("account refresher %q is already registered", service)
	}
	c.accountRefreshers[service] = refresher
	return nil
}

func (c *Catalog) AccountTokenRefresher(service string) (AccountTokenRefresher, bool) {
	refresher, ok := c.accountRefreshers[service]
	return refresher, ok
}

func (c *Catalog) RegisterAccountUnlinkHook(service string, hook AccountUnlinkHook) error {
	if service == "" {
		return invalid("account unlink hook has an empty service")
	}
	if hook == nil {
		return invalid("account unlink hook %q has no implementation", service)
	}
	if _, exists := c.accountUnlinkHooks[service]; exists {
		return invalid("account unlink hook %q is already registered", service)
	}
	c.accountUnlinkHooks[service] = hook
	return nil
}

func (c *Catalog) AccountUnlinkHook(service string) (AccountUnlinkHook, bool) {
	hook, ok := c.accountUnlinkHooks[service]
	return hook, ok
}

func (c *Catalog) RegisterProviderWebhookLifecycle(service string, lifecycle ProviderWebhookLifecycle) error {
	if service == "" {
		return invalid("webhook lifecycle has an empty service")
	}
	if lifecycle == nil {
		return invalid("webhook lifecycle %q has no implementation", service)
	}
	if _, exists := c.webhookLifecycles[service]; exists {
		return invalid("webhook lifecycle %q is already registered", service)
	}
	c.webhookLifecycles[service] = lifecycle
	return nil
}

func (c *Catalog) ProviderWebhookLifecycle(service string) (ProviderWebhookLifecycle, bool) {
	lifecycle, ok := c.webhookLifecycles[service]
	return lifecycle, ok
}

func (c *Catalog) RegisterProviderWebhookReceiver(service string, receiver ProviderWebhookReceiver) error {
	if service == "" {
		return invalid("webhook receiver has an empty service")
	}
	if receiver == nil {
		return invalid("webhook receiver %q has no implementation", service)
	}
	if _, exists := c.webhookReceivers[service]; exists {
		return invalid("webhook receiver %q is already registered", service)
	}
	c.webhookReceivers[service] = receiver
	return nil
}

func (c *Catalog) ProviderWebhookReceiver(service string) (ProviderWebhookReceiver, bool) {
	receiver, ok := c.webhookReceivers[service]
	return receiver, ok
}

func (c *Catalog) Actions() []ActionDefinition {
	list := make([]ActionDefinition, 0, len(c.actions))
	for _, def := range c.actions {
		list = append(list, def)
	}
	sort.Slice(list, func(i, j int) bool {
		return capabilityKey(list[i].Service, list[i].Name) < capabilityKey(list[j].Service, list[j].Name)
	})
	return list
}

func (c *Catalog) Reactions() []ReactionDefinition {
	list := make([]ReactionDefinition, 0, len(c.reactions))
	for _, def := range c.reactions {
		list = append(list, def)
	}
	sort.Slice(list, func(i, j int) bool {
		return capabilityKey(list[i].Service, list[i].Name) < capabilityKey(list[j].Service, list[j].Name)
	})
	return list
}

func (c *Catalog) Conditions() []ConditionDefinition {
	list := make([]ConditionDefinition, 0, len(c.conditions))
	for _, def := range c.conditions {
		list = append(list, def)
	}
	sort.Slice(list, func(i, j int) bool {
		return capabilityKey(list[i].Service, list[i].Name) < capabilityKey(list[j].Service, list[j].Name)
	})
	return list
}

func validateCapability(service, name, displayName string, params []Param, publishes []Publish) error {
	if service == "" {
		return invalid("capability has an empty service")
	}
	if name == "" {
		return invalid("capability %q has an empty name", service)
	}
	if displayName == "" {
		return invalid("capability %q/%q has no display name", service, name)
	}

	paramKeys := make(map[string]bool, len(params))
	for _, param := range params {
		if param.Key == "" {
			return invalid("capability %q/%q has a parameter with an empty key", service, name)
		}
		if paramKeys[param.Key] {
			return invalid("capability %q/%q has duplicate parameter %q", service, name, param.Key)
		}
		paramKeys[param.Key] = true
		switch param.Type {
		case ParamString, ParamText, ParamNumber, ParamBoolean, ParamSelect, ParamURL, ParamJSON:
		default:
			return invalid("capability %q/%q has unknown parameter type %q", service, name, param.Type)
		}
		if param.Type == ParamSelect && len(param.Options) == 0 {
			return invalid("capability %q/%q select parameter %q has no options", service, name, param.Key)
		}
		if param.Format != "" {
			if param.Format != ParamFormatCron {
				return invalid("capability %q/%q parameter %q has unknown format %q", service, name, param.Key, param.Format)
			}
			if param.Type != ParamString && param.Type != ParamText {
				return invalid("capability %q/%q parameter %q cannot use format %q on type %q", service, name, param.Key, param.Format, param.Type)
			}
		}
	}

	publishKeys := make(map[string]bool, len(publishes))
	for _, publish := range publishes {
		if publish.Key == "" {
			return invalid("capability %q/%q has a published key with an empty name", service, name)
		}
		if publishKeys[publish.Key] {
			return invalid("capability %q/%q publishes %q twice", service, name, publish.Key)
		}
		publishKeys[publish.Key] = true
		switch publish.Type {
		case PublishString, PublishNumber, PublishBoolean, PublishObject, PublishArray, PublishAny:
		default:
			return invalid("capability %q/%q has unknown publish type %q", service, name, publish.Type)
		}
	}

	return nil
}

func publishedKey(defPublishes []Publish, key string) (Publish, bool) {
	for _, publish := range defPublishes {
		if publish.Key == key {
			return publish, true
		}
	}
	return Publish{}, false
}

func definitionForNode(c *Catalog, kind, service, name string) (params []Param, publishes []Publish, ok bool) {
	switch kind {
	case KindAction:
		def, found := c.Action(service, name)
		return def.Params, def.Publishes, found
	case KindCondition:
		def, found := c.Condition(service, name)
		return def.Params, def.Publishes, found
	case KindReaction:
		def, found := c.Reaction(service, name)
		return def.Params, def.Publishes, found
	default:
		return nil, nil, false
	}
}
