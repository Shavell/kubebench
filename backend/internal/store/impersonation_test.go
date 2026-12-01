package store

import (
	"reflect"
	"testing"
)

// everySetting has every field of the impersonation settings set.
var everySetting = Impersonation{
	Enabled: true, UserPrefix: "kubebench:", ExternalUserPrefix: "sso:", GroupPrefix: "oidc:", RoleGroup: true, SourceExtra: true,
}

func TestEncodeImpersonation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings Impersonation
		want     string
	}{
		{"settings never configured", Impersonation{}, ""},
		{"settings turned off with a prefix kept", Impersonation{UserPrefix: "kubebench:"},
			`{"enabled":false,"userPrefix":"kubebench:","externalUserPrefix":"","groupPrefix":"","roleGroup":false,"sourceExtra":false}`},
		{"every setting", everySetting,
			`{"enabled":true,"userPrefix":"kubebench:","externalUserPrefix":"sso:","groupPrefix":"oidc:","roleGroup":true,"sourceExtra":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := encodeImpersonation(tc.settings)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("encodeImpersonation = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestDecodeImpersonation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stored string
		want   Impersonation
	}{
		{"an empty column", "", Impersonation{}},
		{"every setting",
			`{"enabled":true,"userPrefix":"kubebench:","externalUserPrefix":"sso:","groupPrefix":"oidc:","roleGroup":true,"sourceExtra":true}`,
			everySetting},
		{"fields left out", `{"enabled":true}`, Impersonation{Enabled: true}},
		{"an unknown field", `{"enabled":true,"future":1}`, Impersonation{Enabled: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeImpersonation(tc.stored)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("decodeImpersonation = %+v, want %+v", got, tc.want)
			}
		})
	}

	t.Run("text that is not JSON", func(t *testing.T) {
		got, err := decodeImpersonation("on")
		if err == nil || err.Error() != "invalid character 'o' looking for beginning of value" {
			t.Fatalf("error = %v", err)
		}
		if got != (Impersonation{}) {
			t.Fatalf("settings = %+v, want none", got)
		}
	})
}
