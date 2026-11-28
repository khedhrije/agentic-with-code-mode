package guard

import (
	"encoding/json"
	"testing"
)

func TestBilanSuccess(t *testing.T) {
	calls := []CallRecord{
		{Tool: "crm.list_orders", Status: "ok"},
		{Tool: "crm.get_order", Status: "ok"},
		{Tool: "crm.cancel_order", Status: "ok"},
	}
	b := BuildBilan(calls, false)
	if b.Appels != 3 || b.Echecs != 0 || b.EcrituresOK != 1 {
		t.Fatalf("bilan = %+v", b)
	}
	if b.HasIssues() {
		t.Error("should not have issues")
	}
}

func TestBilanPartialFailure(t *testing.T) {
	calls := []CallRecord{
		{Tool: "crm.list_orders", Status: "ok"},
		{Tool: "crm.cancel_order", Status: "error"},
	}
	b := BuildBilan(calls, false)
	if b.Echecs != 1 || b.EcrituresOK != 0 {
		t.Fatalf("bilan = %+v", b)
	}
	if !b.HasIssues() {
		t.Error("should have issues")
	}
	if len(b.DetailsEchecs) != 1 || b.DetailsEchecs[0].Outil != "crm.cancel_order" {
		t.Errorf("details = %+v", b.DetailsEchecs)
	}
}

func TestBilanRefusedAndExpired(t *testing.T) {
	calls := []CallRecord{
		{Tool: "crm.cancel_order", Status: "denied"},
		{Tool: "billing.create_refund", Status: "expired"},
	}
	b := BuildBilan(calls, false)
	if b.EcrituresRefusees != 1 || b.EcrituresExpirees != 1 {
		t.Fatalf("bilan = %+v", b)
	}
	if !b.HasIssues() {
		t.Error("should have issues")
	}
}

func TestInjectBilan(t *testing.T) {
	original := json.RawMessage(`{"total":42,"_bilan":{"fake":true}}`)
	b := &Bilan{Appels: 5, Echecs: 1}
	result := InjectBilan(original, b)

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(result, &obj); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// _bilan should be the real bilan, not the program's fake.
	if _, ok := obj["_bilan_programme"]; !ok {
		t.Error("program _bilan should be renamed to _bilan_programme")
	}
	bilanJSON, ok := obj["_bilan"]
	if !ok {
		t.Fatal("_bilan missing from result")
	}
	var extracted Bilan
	if err := json.Unmarshal(bilanJSON, &extracted); err != nil {
		t.Fatalf("unmarshal bilan: %v", err)
	}
	if extracted.Appels != 5 || extracted.Echecs != 1 {
		t.Errorf("extracted = %+v", extracted)
	}
}

func TestExtractBilan(t *testing.T) {
	b := &Bilan{Appels: 3, Echecs: 0, EcrituresOK: 1}
	payload := InjectBilan(json.RawMessage(`{"result":"ok"}`), b)
	extracted := ExtractBilan(payload)
	if extracted == nil {
		t.Fatal("extractBilan returned nil")
	}
	if extracted.Appels != 3 {
		t.Errorf("appels = %d", extracted.Appels)
	}
}

func TestExtractBilanMissing(t *testing.T) {
	if ExtractBilan(json.RawMessage(`{"x":1}`)) != nil {
		t.Error("should return nil when _bilan is absent")
	}
}

func TestBilanSummary(t *testing.T) {
	clean := &Bilan{Appels: 3, EcrituresOK: 1}
	if contains(clean.Summary(), "échec") {
		t.Errorf("clean summary mentions échec: %s", clean.Summary())
	}

	dirty := &Bilan{Appels: 5, Echecs: 1, EcrituresRefusees: 1, Interrompu: true}
	s := dirty.Summary()
	if !contains(s, "échec") || !contains(s, "refus") || !contains(s, "interrompu") {
		t.Errorf("dirty summary = %s", s)
	}
}
