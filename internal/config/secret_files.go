package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// secretFileSettings may each be given in a file instead, named by NAME_FILE, as Docker
// secrets are mounted, so a stack file need not carry the value.
var secretFileSettings = []string{"DATABASE_URL", "REDIS_URL", "JWT_SECRET", "ENCRYPTION_KEY"}

// EnvOrFile is the setting name: the environment's NAME, or, when NAME_FILE is set, the
// contents of the file it names, less one trailing line ending. Both set, and an empty or
// unreadable file, are errors. An empty variable counts as unset, as a compose file's
// ${NAME:-} passes one.
func EnvOrFile(name string) (string, error) {
	path := os.Getenv(name + "_FILE")
	if path == "" {
		return os.Getenv(name), nil
	}
	if os.Getenv(name) != "" {
		return "", fmt.Errorf("%s and %s_FILE are both set: set one of them", name, name)
	}
	b, err := os.ReadFile(path) //nolint:gosec // the operator's own NAME_FILE, read as the PUID user
	if err != nil {
		// Not the path: a value set under the _FILE name by mistake would be printed.
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err
		}
		return "", fmt.Errorf("%s_FILE: cannot read the file it names: %w", name, err)
	}
	v := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	if v == "" {
		return "", fmt.Errorf("%s_FILE names an empty file", name)
	}
	return v, nil
}

// applySecretFiles sets each of secretFileSettings that has a NAME_FILE from its file.
func (c *Config) applySecretFiles() error {
	fields := map[string]*string{
		"DATABASE_URL": &c.DatabaseURL, "REDIS_URL": &c.RedisURL, "JWT_SECRET": &c.JWTSecret, "ENCRYPTION_KEY": &c.EncryptionKey,
	}
	for _, name := range secretFileSettings {
		if os.Getenv(name+"_FILE") == "" {
			continue
		}
		v, err := EnvOrFile(name)
		if err != nil {
			return err
		}
		*fields[name] = v
	}
	return nil
}
