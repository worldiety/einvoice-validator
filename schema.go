package einvoice

import (
	"fmt"
	"sync"

	"github.com/worldiety/einvoice-validator/internal/dom"
	xsd "github.com/worldiety/einvoice-validator/internal/xsd"
	"github.com/worldiety/einvoice-validator/rules"
)

type lazySchema struct {
	once   sync.Once
	schema *xsd.Schema
	err    error
}

var schemas sync.Map // path -> *lazySchema

// validateSchema validates a document against the XML schema at path in the
// embedded rules.
func validateSchema(path string, doc *dom.Node) ([]Finding, error) {
	v, _ := schemas.LoadOrStore(path, &lazySchema{})
	l := v.(*lazySchema)
	l.once.Do(func() { l.schema, l.err = xsd.Load(rules.FS, path) })
	if l.err != nil {
		return nil, fmt.Errorf("einvoice: schema %s: %w", path, l.err)
	}
	return l.schema.Validate(doc), nil
}
