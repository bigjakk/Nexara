package config

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/bigjakk/nexara/internal/redact"
)

// shownTexts are the text settings whose values Shown gives. Any other one, a secret or
// one added since, says only that it is set.
var shownTexts = map[string]bool{
	"LOG_LEVEL": true, "LOG_RETENTION": true, "TRUSTED_PROXIES": true, "PROXY_HEADER": true, "CORS_ALLOW_ORIGINS": true,
	"WS_ALLOWED_ORIGINS": true, "DATA_DIR": true, "PPROF_PORT": true, "CHANGELOG_REPO": true, "SECURE_COOKIES": true,
}

// Shown is every setting by its environment variable, for the support bundle: a number, a
// duration or a switch as it is, a text only when shownTexts names it.
func (c *Config) Shown() map[string]string {
	v := reflect.ValueOf(c).Elem()
	out := make(map[string]string, v.NumField())
	for i := range v.NumField() {
		name := v.Type().Field(i).Tag.Get("envconfig")
		value := fmt.Sprint(v.Field(i).Interface())
		isText := false
		switch t := v.Field(i).Interface().(type) {
		case string:
			isText = true
		case []string:
			isText, value = true, strings.Join(t, ",")
		}
		if isText && value != "" && !shownTexts[name] {
			value = redact.Set
		}
		out[name] = value
	}
	return out
}
