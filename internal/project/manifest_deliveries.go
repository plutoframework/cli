package project

import (
	"fmt"
	"go/token"
	"regexp"
	"strings"
)

// Outbound deliveries. A [[deliveries]] entry declares one message an
// authored write body may queue and a sender that transmits it. Generated
// code owns everything with authority: the transactional enqueue on scope.Tx
// (tenant and attempt budget are never arguments), the worker handler that
// decodes the typed message, and the transport settings read from the
// environment. The authored sender is a capability-less package: it receives
// the decoded message and its settings and may import a delivery client, but
// never application, scope, storage, database or Pluto authority packages.
//
// Delivery is at least once. A failed send is retried by pluto-jobs until the
// declared finite max_attempts, with the same idempotency key on every
// attempt. It is never exactly once. This phase stores the message in
// plaintext in the job row; sealing secret fields is deferred work.

const (
	deliveryKindPrefix = "delivery."
	deliveryEnvPrefix  = "DELIVERY_"

	maxDeliveryName     = 24
	maxDeliveryAttempts = 100
	maxDeliverySettings = 16
	maxDeliverySetting  = 32
)

var deliverySettingName = regexp.MustCompile(`^[a-z][a-z0-9]*(?:_[a-z0-9]+)*$`)

// Delivery declares one outbound message and its finite delivery budget.
type Delivery struct {

	// Name is a lowercase identifier. It names the generated message, sender
	// and handler packages, the job kind and the environment settings.
	Name string `toml:"name"`

	// Message is the declared [[models]] id of the typed message.
	Message string `toml:"message"`

	// MaxAttempts is the finite number of send attempts, 1 to 100.
	MaxAttempts int `toml:"max_attempts"`

	// Settings names the transport settings the sender needs, for example
	// smtp_addr. Each is read from <PREFIX>DELIVERY_<NAME>_<SETTING> by
	// generated wiring and handed to the sender; the sender never reads the
	// environment.
	Settings []string `toml:"settings,omitempty"`
}

// JobKind is the pluto-jobs kind of the delivery.
func (d Delivery) JobKind() string {
	return deliveryKindPrefix + d.Name
}

// GoName is the exported identifier of the delivery.
func (d Delivery) GoName() string {
	return strings.ToUpper(d.Name[:1]) + d.Name[1:]
}

// SettingEnv is the environment variable suffix of one setting, after the
// project environment prefix.
func (d Delivery) SettingEnv(setting string) string {
	return deliveryEnvPrefix + strings.ToUpper(d.Name) + "_" +
		strings.ToUpper(setting)
}

// deliverySetting is one transport setting ready for rendering.
type deliverySetting struct {
	Name   string
	GoName string
	Env    string
}

// deliveryView is one delivery ready for rendering.
type deliveryView struct {
	Name        string
	Upper       string
	GoName      string
	Kind        string
	MaxAttempts int
	Fields      []SeamModelField
	Time        bool
	JSON        bool
	Settings    []deliverySetting
}

// DeliveryViews resolves every declaration against its message model.
func (m Manifest) DeliveryViews() ([]deliveryView, error) {
	views := make([]deliveryView, 0, len(m.Deliveries))

	for _, delivery := range m.Deliveries {
		group, name, ok := splitQualified(delivery.Message)
		if !ok {
			return nil, fmt.Errorf(
				"delivery %s: message %q is not a model id",
				delivery.Name,
				delivery.Message,
			)
		}

		models, err := seamModels(m, group)
		if err != nil {
			return nil, err
		}

		view := deliveryView{
			Name:        delivery.Name,
			Upper:       strings.ToUpper(delivery.Name),
			GoName:      delivery.GoName(),
			Kind:        delivery.JobKind(),
			MaxAttempts: delivery.MaxAttempts,
		}

		found := false

		for _, model := range models {
			if model.Name != name {
				continue
			}

			found = true
			view.Fields = model.Fields
		}

		if !found {
			return nil, fmt.Errorf(
				"delivery %s: message model %s is not declared",
				delivery.Name,
				delivery.Message,
			)
		}

		for _, field := range view.Fields {
			view.Time = view.Time || field.GoType == "time.Time"
			view.JSON = view.JSON || field.GoType == "json.RawMessage"
		}

		for _, setting := range delivery.Settings {
			view.Settings = append(view.Settings, deliverySetting{
				Name:   setting,
				GoName: seamGoName(setting),
				Env:    delivery.SettingEnv(setting),
			})
		}

		views = append(views, view)
	}

	return views, nil
}

// HasDeliveries reports whether any outbound delivery is declared; templates
// use it to render the delivery seam.
func (m Manifest) HasDeliveries() bool {
	return len(m.Deliveries) > 0
}

// validateDeliveries checks every declaration with a specific diagnostic.
func validateDeliveries(m Manifest, models map[string]Model) error {
	if len(m.Deliveries) == 0 {
		return nil
	}

	if !hasAuthoredOperations(m) {
		return fmt.Errorf(
			"deliveries require at least one body = \"authored\" " +
				"operation: its logic enqueues through the scope " +
				"transaction",
		)
	}

	kinds := map[string]bool{}
	for _, job := range m.Jobs {
		kinds[job.Kind] = true
	}

	seen := map[string]bool{}

	for _, delivery := range m.Deliveries {
		if err := delivery.validate(models); err != nil {
			return fmt.Errorf("delivery %q: %w", delivery.Name, err)
		}

		if seen[delivery.Name] {
			return fmt.Errorf("duplicate delivery %s", delivery.Name)
		}

		seen[delivery.Name] = true

		if kinds[delivery.JobKind()] {
			return fmt.Errorf(
				"delivery %s collides with the job kind %s",
				delivery.Name,
				delivery.JobKind(),
			)
		}
	}

	return nil
}

func (d Delivery) validate(models map[string]Model) error {
	if !packageName.MatchString(d.Name) ||
		token.Lookup(d.Name).IsKeyword() ||
		len(d.Name) > maxDeliveryName {
		return fmt.Errorf(
			"name must be a lowercase Go identifier of at most %d bytes",
			maxDeliveryName,
		)
	}

	if d.Message == "" {
		return fmt.Errorf(
			"message is required: name the declared [[models]] id of the " +
				"typed message",
		)
	}

	if _, ok := models[d.Message]; !ok {
		return fmt.Errorf(
			"message model %q is not a declared [[models]] entry",
			d.Message,
		)
	}

	if d.MaxAttempts == 0 {
		return fmt.Errorf(
			"max_attempts is required: declare a finite delivery budget " +
				"of 1 to 100 attempts",
		)
	}

	if d.MaxAttempts < 1 || d.MaxAttempts > maxDeliveryAttempts {
		return fmt.Errorf(
			"max_attempts %d is invalid: the budget must be finite, 1 to %d",
			d.MaxAttempts,
			maxDeliveryAttempts,
		)
	}

	return d.validateSettings()
}

func (d Delivery) validateSettings() error {
	if len(d.Settings) > maxDeliverySettings {
		return fmt.Errorf("at most %d settings", maxDeliverySettings)
	}

	seen := map[string]bool{}

	for _, setting := range d.Settings {
		if !deliverySettingName.MatchString(setting) ||
			len(setting) > maxDeliverySetting {
			return fmt.Errorf(
				"setting %q must be snake_case of at most %d bytes",
				setting,
				maxDeliverySetting,
			)
		}

		goName := seamGoName(setting)
		if seen[goName] {
			return fmt.Errorf("setting %q repeats or collides", setting)
		}

		seen[goName] = true
	}

	return nil
}
