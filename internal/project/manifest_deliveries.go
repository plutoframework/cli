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
// attempt. It is never exactly once.
//
// A message field named in secrets is sealed at rest. The generated enqueue
// seals it with AES-256-GCM before the job row is inserted and the generated
// worker opens it just before it calls the authored sender, so the stored
// payload never holds the plaintext. The key comes from the environment,
// read by generated code only, and no sealed or plain value is ever logged.

const (
	deliveryKindPrefix = "delivery."
	deliveryEnvPrefix  = "DELIVERY_"

	// deliverySealSetting is the reserved environment setting that carries
	// the sealing key of a delivery with secret fields.
	deliverySealSetting = "seal_key"

	maxDeliveryName     = 24
	maxDeliveryAttempts = 100
	maxDeliverySettings = 16
	maxDeliverySetting  = 32
	maxDeliverySecrets  = 16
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

	// Secrets names the message fields that carry secrets, for example a
	// password, one-time code or token. Each must be a string or hex field
	// of the message model. The generated enqueue seals them before the job
	// row is inserted and the generated worker opens them just before the
	// authored sender runs. The sealing key is read from
	// <PREFIX>DELIVERY_<NAME>_SEAL_KEY: a base64 encoded 32-byte key.
	Secrets []string `toml:"secrets,omitempty"`
}

// SealEnv is the environment variable suffix of the sealing key, after the
// project environment prefix. Only a delivery with secrets reads it.
func (d Delivery) SealEnv() string {
	return d.SettingEnv(deliverySealSetting)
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

	// Secrets are the message fields sealed at rest, in declaration order;
	// SealEnv is the environment variable of their key.
	Secrets []SeamModelField
	SealEnv string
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

		for _, secret := range delivery.Secrets {
			for _, field := range view.Fields {
				if field.Name == secret {
					view.Secrets = append(view.Secrets, field)
				}
			}
		}

		if len(view.Secrets) > 0 {
			view.SealEnv = delivery.SealEnv()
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

// HasDeliverySecrets reports whether any delivery seals secret message
// fields at rest; templates use it to render the sealing package and key
// wiring.
func (m Manifest) HasDeliverySecrets() bool {
	for _, delivery := range m.Deliveries {
		if len(delivery.Secrets) > 0 {
			return true
		}
	}

	return false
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

	if err := d.validateSecrets(models[d.Message]); err != nil {
		return err
	}

	return d.validateSettings()
}

// validateSecrets checks that every secret names a distinct string or hex
// field of the message model. Only those fields are sealed as text; sealing
// any other type would change the typed message the sender receives.
func (d Delivery) validateSecrets(model Model) error {
	if len(d.Secrets) == 0 {
		return nil
	}

	if len(d.Secrets) > maxDeliverySecrets {
		return fmt.Errorf("at most %d secrets", maxDeliverySecrets)
	}

	types := map[string]string{}

	for _, field := range model.Fields {
		match := modelField.FindStringSubmatch(field)
		if match != nil {
			types[match[1]] = match[2]
		}
	}

	seen := map[string]bool{}

	for _, secret := range d.Secrets {
		kind, ok := types[secret]
		if !ok {
			return fmt.Errorf(
				"secret %q is not a field of message model %s",
				secret,
				d.Message,
			)
		}

		if kind != "string" && kind != "hex" {
			return fmt.Errorf(
				"secret %q has type %s: only string and hex message "+
					"fields can be sealed",
				secret,
				kind,
			)
		}

		if seen[secret] {
			return fmt.Errorf("secret %q is repeated", secret)
		}

		seen[secret] = true
	}

	for _, setting := range d.Settings {
		if setting == deliverySealSetting {
			return fmt.Errorf(
				"setting %q is reserved: the sealing key of a delivery "+
					"with secrets is read from <PREFIX>%s",
				setting,
				d.SealEnv(),
			)
		}
	}

	return nil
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
