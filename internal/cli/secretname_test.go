package cli

import "testing"

func TestIsSecretName(t *testing.T) {
	for name, want := range map[string]bool{
		".env": true, ".ENV.local": true, "id_ed25519": true, "server.pem": true, "tls.key": true,
		"credentials": true, "credentials.json": true, ".npmrc": true, ".netrc": true, ".pypirc": true,
		"cert.p12": true, "cert.PFX": true, "putty.ppk": true, "keystore.jks": true,
		"service-account.json": true, "service-account-prod.json": true,
		"moon.yaml": false, "README.md": false, "service-account.md": false, "skill.json": false,
	} {
		if got := isSecretName(name); got != want {
			t.Errorf("isSecretName(%q) = %v, want %v", name, got, want)
		}
	}
}
