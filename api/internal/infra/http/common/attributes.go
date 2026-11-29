package common

import (
	"fmt"
	"html/template"
)

// SatAttr renders a data attribute holding an integer. html/template treats "data-on*" names as
// JS event handlers and would escape the value as JavaScript, so the attribute is built here.
// The name is a template literal and the value an int64, so nothing user-controlled is emitted.
func SatAttr(name string, value int64) template.HTMLAttr {
	return template.HTMLAttr(fmt.Sprintf(`%s="%d"`, name, value))
}
