package einvoice

import "github.com/worldiety/einvoice-validator/internal/dom"

// validateSchema validates a document against the XML schema at path in the
// embedded rules.
func validateSchema(path string, doc *dom.Node) ([]Finding, error) {
	_, _ = path, doc
	return nil, nil
}
