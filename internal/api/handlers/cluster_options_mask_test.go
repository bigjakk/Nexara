package handlers

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/bigjakk/nexara/internal/proxmox"
)

func TestMaskProxyCredentials(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, in, want, secret string }{
		{"user and password", "http://user:secret@192.0.2.40:3128/", "http://(set)@192.0.2.40:3128/", "secret"},
		{"hash in the password", "http://svc@example.com:#Pw9x@192.0.2.40:3128/", "http://(set)@192.0.2.40:3128/", "Pw9x"},
		{"question mark in the password", "http://svc:12?ab@192.0.2.40:3128/", "http://(set)@192.0.2.40:3128/", "12?ab"},
		{"no credentials", "http://192.0.2.40:3128/", "http://192.0.2.40:3128/", ""},
		{"no scheme", "svc:pw@192.0.2.40:3128", "(set)", "pw"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := maskProxyCredentials(tt.in)
			if got != tt.want || (tt.secret != "" && strings.Contains(got, tt.secret)) {
				t.Fatalf("maskProxyCredentials(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestClusterOptionsViewClassifiesEveryField fails when a proxmox.ClusterOptions
// field is not classified: the options read reaches every Viewer, so a new field
// must default to reaching nobody until someone decides (as the node views do).
func TestClusterOptionsViewClassifiesEveryField(t *testing.T) {
	t.Parallel()
	const (
		viewer = "viewer" // every reader
		manage = "manage" // manage:cluster only
		never  = "never"  // no reader
	)
	classes := map[string]string{
		"Console": viewer, "Keyboard": viewer, "Language": viewer, "EmailFrom": viewer, "HTTPProxy": viewer,
		"MacPrefix": viewer, "Migration": viewer, "Replication": viewer, "BWLimit": viewer, "NextID": viewer,
		"HA": viewer, "Fencing": viewer, "CRS": viewer, "MaxWorkers": viewer, "U2F": viewer, "WebAuthn": viewer,
		"TokenPolicy": viewer, "ConsentText": viewer, "Location": viewer, "RegisteredTags": viewer,
		"UserTagAccess": viewer, "TagStyle": viewer, "AllowedTags": viewer,
		"Description": manage, "Digest": never,
	}
	for _, field := range reflect.VisibleFields(reflect.TypeOf(proxmox.ClusterOptions{})) {
		t.Run(field.Name, func(t *testing.T) {
			class, ok := classes[field.Name]
			if !ok {
				t.Fatalf("proxmox.ClusterOptions has a field %s this test does not classify: decide who may read it "+
					"and add it to classes and to clusterOptionsView", field.Name)
			}
			marker := "sentinel-value-of-" + field.Name
			var opts proxmox.ClusterOptions
			target := reflect.ValueOf(&opts).Elem().FieldByIndex(field.Index)
			switch {
			case target.Type() == reflect.TypeOf(proxmox.FlexInt(0)):
				target.SetInt(424242)
				marker = "424242"
			case target.Kind() == reflect.String:
				target.SetString(marker)
			case target.Kind() == reflect.Map:
				target.Set(reflect.ValueOf(proxmox.PropertyObject{"k": marker}))
			case target.Kind() == reflect.Slice:
				target.Set(reflect.ValueOf([]string{marker}))
			case target.Kind() == reflect.Interface:
				target.Set(reflect.ValueOf(marker))
			default:
				t.Fatalf("%s is a %s, which this test does not know how to fill", field.Name, target.Type())
			}
			for _, canManage := range []bool{false, true} {
				out, err := json.Marshal(clusterOptionsView(opts, canManage))
				if err != nil {
					t.Fatal(err)
				}
				want := class == viewer || (class == manage && canManage)
				if has := strings.Contains(string(out), marker); has != want {
					t.Errorf("canManage=%v: the view %s carries %s = %v, want %v", canManage, out, field.Name, has, want)
				}
			}
		})
	}
}
