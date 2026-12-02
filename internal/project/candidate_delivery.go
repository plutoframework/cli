package project

import (
	"fmt"
)

// Layout of one declared outbound delivery. The message, contract, handler
// and wiring are managed; the sender is authored, created once, and confined
// by canonical import checks instead of trusted by content.
const (
	deliveryMessagesDir = "internal/messages/"
	deliverySendersDir  = "internal/senders/"
	deliveryHandlerDir  = "internal/delivery/"
	deliveryWiringFile  = "internal/app/candidate_delivery_gen.go"

	// deliverySealFile is the shared sealing package of every delivery with
	// secret fields. It is generated only when one is declared.
	deliverySealFile = "internal/deliveryseal/seal_gen.go"
)

func deliveryMessageFile(name string) string {
	return deliveryMessagesDir + name + "/message_gen.go"
}

func deliveryContractFile(name string) string {
	return deliverySendersDir + name + "/contract_gen.go"
}

func deliverySenderFile(name string) string {
	return deliverySendersDir + name + "/sender.go"
}

func deliveryHandlerFile(name string) string {
	return deliveryHandlerDir + name + "/handler_gen.go"
}

// candidateDeliveryManaged renders the generated half of every declared
// delivery: the typed message, the sender contract, the worker handler and
// the app wiring that reads the transport settings from the environment.
func candidateDeliveryManaged(m Manifest) (map[string][]byte, error) {
	files := map[string][]byte{}
	if !m.HasDeliveries() {
		return files, nil
	}

	views, err := m.DeliveryViews()
	if err != nil {
		return nil, err
	}

	for _, view := range views {
		data := dataFor(m, Endpoint{})
		data.Delivery = view

		for path, name := range map[string]string{
			deliveryMessageFile(view.Name):  "candidate_delivery_message.go",
			deliveryContractFile(view.Name): "candidate_delivery_contract.go",
			deliveryHandlerFile(view.Name):  "candidate_delivery_handler.go",
		} {
			source, err := render(name, data)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}

			files[path] = source
		}
	}

	data := dataFor(m, Endpoint{})
	data.Deliveries = views

	for _, view := range views {
		data.DeliveryEnv = data.DeliveryEnv || len(view.Settings) > 0 ||
			len(view.Secrets) > 0
	}

	source, err := render("candidate_delivery_wiring.go", data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", deliveryWiringFile, err)
	}

	files[deliveryWiringFile] = source

	if m.HasDeliverySecrets() {
		source, err := render("candidate_delivery_seal.go", data)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", deliverySealFile, err)
		}

		files[deliverySealFile] = source
	}

	return files, nil
}

// DeliverySenderStubs returns the create-once authored senders of the named
// deliveries. Callers write only missing files and never overwrite one.
func DeliverySenderStubs(
	m Manifest,
	names ...string,
) (map[string][]byte, error) {
	files := map[string][]byte{}
	if m.Boundary.Mode != "candidate" || !m.HasDeliveries() {
		return files, nil
	}

	views, err := m.DeliveryViews()
	if err != nil {
		return nil, err
	}

	wanted := map[string]bool{}
	for _, name := range names {
		wanted[name] = true
	}

	for _, view := range views {
		if len(names) > 0 && !wanted[view.Name] {
			continue
		}

		data := dataFor(m, Endpoint{})
		data.Delivery = view

		source, err := render("candidate_delivery_sender.go", data)
		if err != nil {
			return nil, err
		}

		files[deliverySenderFile(view.Name)] = source
	}

	return files, nil
}

// deliveryFile reports whether path is a generated file of a declared
// delivery that legitimately handles pluto-jobs deliveries: its worker
// handler, the app wiring that binds it and the scope Tx enqueue.
func (m Manifest) deliveryFile(path string) bool {
	if !m.HasDeliveries() {
		return false
	}

	if path == deliveryWiringFile || path == scopeDeliveryFile {
		return true
	}

	for _, delivery := range m.Deliveries {
		if path == deliveryHandlerFile(delivery.Name) {
			return true
		}
	}

	return false
}
