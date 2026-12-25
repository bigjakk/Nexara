package redisutil

import (
	"strings"
	"testing"
)

// A password with one of these characters unescaped makes the URL unreadable, and the
// parser's error quotes it. That error is logged, and the log is handed out (Admin > Logs).
func TestNewClientLazy_KeepsThePasswordOutOfItsError(t *testing.T) {
	t.Parallel()
	for _, url := range []string{
		"redis://:hunter2/x@192.0.2.5:6379/0", "redis://:hunter2?x@192.0.2.5:6379", "redis://:hunter2#x@192.0.2.5:6379", "redis://:hunter2%zz@192.0.2.5",
	} {
		if _, err := NewClientLazy(url); err == nil || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("NewClientLazy(%q) = %v, want an error without the password", url, err)
		}
	}
}
