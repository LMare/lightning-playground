package sse

import (
	"encoding/json"
	"fmt"
	"reflect"
)

// encode transforme n'importe quelle valeur en string pour SSE
func encode(v interface{}) string {
	switch val := v.(type) {
	case string:
		return val
	case fmt.Stringer:
		return val.String()
	default:
		// Si c'est un type simple (int, float, bool, etc.)
		rv := reflect.ValueOf(v)
		switch rv.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64, reflect.Bool:
			return fmt.Sprintf("%v", v)
		default:
			// Structs, slices, maps, etc. → JSON
			jsonData, err := json.Marshal(v)
			if err != nil {
				return fmt.Sprintf("error: %v", err)
			}
			return string(jsonData)
		}
	}
}
