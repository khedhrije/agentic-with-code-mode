package guard

import (
	"strings"
	"testing"
)

func TestRedactCreditCard(t *testing.T) {
	// 4111111111111111 passes Luhn.
	input := `{"card":"4111111111111111"}`
	result := Redact([]byte(input))
	if result.Counts["card"] != 1 {
		t.Fatalf("counts = %v", result.Counts)
	}
	if !contains(string(result.Output), "[masqué:card]") {
		t.Errorf("output = %s", string(result.Output))
	}
}

func TestRedactInvalidCardNotMasked(t *testing.T) {
	// 4111111111111112 fails Luhn — should NOT be masked.
	input := `{"card":"4111111111111112"}`
	result := Redact([]byte(input))
	if result.Counts["card"] != 0 {
		t.Fatalf("counts = %v, want 0 (invalid card should not be masked)", result.Counts)
	}
}

func TestRedactIBAN(t *testing.T) {
	input := `{"iban":"FR1420041010050500013M02606"}`
	result := Redact([]byte(input))
	if result.Counts["iban"] != 1 {
		t.Fatalf("counts = %v", result.Counts)
	}
}

func TestRedactJWT(t *testing.T) {
	input := `{"token":"eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N_XgL0n3I9PlFUP0TWsPNg"}`
	result := Redact([]byte(input))
	if result.Counts["jwt"] != 1 {
		t.Fatalf("counts = %v", result.Counts)
	}
}

func TestRedactAPIKey(t *testing.T) {
	// Le corps de la clé est construit à l'exécution : le fichier ne
	// contient jamais une clé complète en clair (scanneurs de secrets).
	body := "sk_live_" + strings.Repeat("x", 24)
	input := `{"key":"` + body + `"}`
	result := Redact([]byte(input))
	if result.Counts["api_key"] != 1 {
		t.Fatalf("counts = %v", result.Counts)
	}
	if !contains(string(result.Output), "[masqué:api_key]") {
		t.Errorf("output = %s", string(result.Output))
	}
}

func TestRedactSensitiveField(t *testing.T) {
	input := `{"password":"secret123","username":"bob"}`
	result := Redact([]byte(input))
	if result.Counts["field"] != 1 {
		t.Fatalf("counts = %v", result.Counts)
	}
	if !contains(string(result.Output), `[masqué:field]`) {
		t.Errorf("output = %s", string(result.Output))
	}
	if !contains(string(result.Output), `"username":"bob"`) {
		t.Errorf("username should not be masked: %s", string(result.Output))
	}
}

func TestRedactPEM(t *testing.T) {
	input := `{"key":"-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0BAQ\n-----END PRIVATE KEY-----"}`
	result := Redact([]byte(input))
	if result.Counts["pem"] != 1 {
		t.Fatalf("counts = %v", result.Counts)
	}
}

func TestRedactCleanData(t *testing.T) {
	input := `{"name":"Jean","total":1234.56}`
	result := Redact([]byte(input))
	if len(result.Counts) != 0 {
		t.Fatalf("counts = %v, want empty", result.Counts)
	}
}

func TestHasSecrets(t *testing.T) {
	if !HasSecrets([]byte(`{"password":"x"}`)) {
		t.Error("should detect secrets")
	}
	if HasSecrets([]byte(`{"name":"x"}`)) {
		t.Error("should not detect secrets in clean data")
	}
}

func TestLuhnValid(t *testing.T) {
	if !luhnValid("4111111111111111") {
		t.Error("4111111111111111 should pass Luhn")
	}
	if luhnValid("4111111111111112") {
		t.Error("4111111111111112 should fail Luhn")
	}
}
