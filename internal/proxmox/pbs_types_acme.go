package proxmox

import (
	"regexp"
	"sort"
	"strings"
)

// PBSACMEAccount is an entry of PBS's ACME account list (proxmox-acme-api
// AcmeAccountEntry): a name and nothing else.
type PBSACMEAccount struct {
	Name string `json:"name"`
}

// PBSACMEAccountInfo is one ACME account as PBS reads it from the ACME
// directory (AccountInfo). Account is the directory's own account object:
// contact addresses, status, whether the terms were agreed.
type PBSACMEAccountInfo struct {
	Account   map[string]any `json:"account"`
	Directory string         `json:"directory"`
	Location  string         `json:"location"`
	TOS       string         `json:"tos,omitempty"`
}

// PBSACMEDirectory is a known ACME directory (KnownAcmeDirectory).
type PBSACMEDirectory struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// PBSACMEChallengeSchema is a DNS challenge plugin's schema, read from PBS's
// own file: the id a plugin names as its api, a name, and the fields its data
// holds (schema.fields).
type PBSACMEChallengeSchema struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Type   string         `json:"type"`
	Schema map[string]any `json:"schema"`
}

// PBSACMEPlugin is an ACME challenge plugin with its credentials left out:
// PBS answers a plugin's data (the DNS provider's API credentials) in the clear
// and Nexara never passes it on, only the names of the keys it holds
// (DataKeys), which is what an editor needs to show what is set.
type PBSACMEPlugin struct {
	Plugin          string   `json:"plugin"`
	Type            string   `json:"type"`
	API             string   `json:"api,omitempty"`
	Disable         *bool    `json:"disable,omitempty"`
	ValidationDelay *int     `json:"validation-delay,omitempty"`
	DataKeys        []string `json:"data_keys"`
}

// pbsACMEPluginWire is PBS's PluginConfig as it arrives, data included. It never
// leaves this package.
type pbsACMEPluginWire struct {
	Plugin          string `json:"plugin"`
	Type            string `json:"type"`
	API             string `json:"api"`
	Data            string `json:"data"`
	Disable         *bool  `json:"disable"`
	ValidationDelay *int   `json:"validation-delay"`
}

func (w pbsACMEPluginWire) plugin() PBSACMEPlugin {
	return PBSACMEPlugin{
		Plugin: w.Plugin, Type: w.Type, API: w.API, Disable: w.Disable,
		ValidationDelay: w.ValidationDelay, DataKeys: acmeDataKeys(w.Data),
	}
}

// acmeDataKeyName is what a DNS plugin's credential is named: an environment
// variable's name. Anything else is not a key name, so a data field PBS could not
// decode (it then answers it still encoded) names nothing.
var acmeDataKeyName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)

// acmeDataKeys are the names in a plugin's data, KEY=value lines: the text
// before the first "=" of a line that has a value, each once, sorted.
func acmeDataKeys(data string) []string {
	seen := map[string]bool{}
	keys := []string{}
	for line := range strings.SplitSeq(data, "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), "=")
		key = strings.TrimSpace(key)
		if found && strings.TrimSpace(value) != "" && acmeDataKeyName.MatchString(key) && !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// PBSNodeACMEConfig is the part of PBS's node configuration that holds ACME
// settings: the account (acme: account=<name>) and up to five domains
// (acmedomain0..4: domain=<name>[,plugin=<id>][,alias=<name>]). The rest of the
// node configuration, an http-proxy that may carry credentials among it, is not
// read.
type PBSNodeACMEConfig struct {
	ACME        string `json:"acme,omitempty"`
	ACMEDomain0 string `json:"acmedomain0,omitempty"`
	ACMEDomain1 string `json:"acmedomain1,omitempty"`
	ACMEDomain2 string `json:"acmedomain2,omitempty"`
	ACMEDomain3 string `json:"acmedomain3,omitempty"`
	ACMEDomain4 string `json:"acmedomain4,omitempty"`
}
