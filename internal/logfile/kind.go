package logfile

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"time"

	"github.com/bigjakk/nexara/internal/redact"
)

// AccessTime is the layout of the time an access-log line begins with, up to its first
// space. The files span days, so it holds the date.
const AccessTime = time.RFC3339

// kind is what the two logs differ in.
type kind struct {
	// name begins the names of the log's files.
	name string
	// clean is a line as it was logged with its secrets masked.
	clean func([]byte) []byte
	// onRead is a line of a file as it is handed out: it masks what reached the file
	// without passing through clean.
	onRead func([]byte) []byte
	// timeOf is when a line was logged; false for one that does not say.
	timeOf func([]byte) (time.Time, bool)
	// note is a line the log writes about itself.
	note func(time.Time, slog.Level, string) []byte
}

var serverKind = kind{
	name:  "server",
	clean: cleanJSON,
	onRead: func(line []byte) []byte {
		if len(line) > 0 && line[0] == '{' {
			return line
		}
		return cleanText(line) // a crash, which the Go runtime writes itself
	},
	timeOf: func(line []byte) (time.Time, bool) {
		rest, isJSON := bytes.CutPrefix(line, []byte(`{"time":"`))
		stamp, _, _ := bytes.Cut(rest, []byte(`"`))
		at, err := time.Parse(time.RFC3339Nano, string(stamp))
		return at, isJSON && err == nil
	},
	note: func(at time.Time, level slog.Level, msg string) []byte {
		b, _ := json.Marshal(struct {
			Time  time.Time `json:"time"`
			Level string    `json:"level"`
			Msg   string    `json:"msg"`
		}{at, level.String(), msg}) // cannot fail: a time and two strings
		return append(b, '\n')
	},
}

var accessKind = kind{
	name:   "access",
	clean:  cleanText,
	onRead: func(line []byte) []byte { return line },
	timeOf: func(line []byte) (time.Time, bool) {
		stamp, _, _ := bytes.Cut(line, []byte(" "))
		at, err := time.Parse(AccessTime, string(stamp))
		return at, err == nil
	},
	note: func(at time.Time, _ slog.Level, msg string) []byte {
		return []byte(at.Format(AccessTime) + " | " + msg + "\n")
	},
}

func cleanText(line []byte) []byte { return []byte(redact.Text(string(line))) }

// cleanJSON masks the secrets in one of slog's lines. It goes string by string, on the
// text each one stands for: a mask over the line itself would cut into the JSON around a
// secret, and take a quoted one to end at its escaped quote. An attribute named for a
// secret has its whole value masked.
func cleanJSON(line []byte) []byte {
	if len(line) == 0 || line[0] != '{' {
		return cleanText(line)
	}
	var out []byte
	copied, key := 0, ""
	for i := 0; i < len(line); i++ {
		if line[i] != '"' {
			continue
		}
		end := stringEnd(line, i)
		var s string
		if end < 0 || json.Unmarshal(line[i:end], &s) != nil {
			return cleanText(line) // not JSON after all
		}
		if end < len(line) && line[end] == ':' {
			key = s
		} else if masked := maskValue(key, s); masked != s {
			out = append(append(out, line[copied:i]...), quote(masked)...)
			copied = end
		}
		i = end - 1
	}
	if copied == 0 {
		return line
	}
	return append(out, line[copied:]...)
}

func maskValue(key, value string) string {
	switch {
	case value == "" || key == "time" || key == "level":
		return value
	case redact.NamesSecret(key):
		return redact.Set
	}
	return redact.Text(value)
}

// stringEnd is the index after the JSON string that opens at i, or -1.
func stringEnd(line []byte, i int) int {
	for j := i + 1; j < len(line); j++ {
		switch line[j] {
		case '\\':
			j++
		case '"':
			return j + 1
		}
	}
	return -1
}

// quote is s as slog writes a string: JSON, with <, > and & as they are.
func quote(s string) []byte {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // cannot fail for a string
	return []byte(strings.TrimSuffix(b.String(), "\n"))
}
