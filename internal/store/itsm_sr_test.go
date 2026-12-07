package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// The check URL credential is re-sealed with the other secrets and the policy version
// moves, so an editor holding the old version cannot write the old ciphertext back.
func TestSecretRotationResealsITSMSRCredential(t *testing.T) {
	db, oldCipher, newCipher := rotationFixture(t)
	sealed, err := oldCipher.Encrypt("itsm-credential")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := db.SaveITSMSRConfig(t.Context(), ITSMSRConfigRecord{ConfigJSON: `{"required":true}`, AuthKeyEnc: sealed, UpdatedBy: "admin"}, 0, nil)
	if err != nil || saved.Version != 1 {
		t.Fatalf("save: %+v %v", saved, err)
	}
	counts, err := db.RotateEncryptedColumns(t.Context(), oldCipher.Decrypt, newCipher.Encrypt)
	if err != nil || counts["itsm_sr_config"] != 1 {
		t.Fatalf("rotation counts %v err %v", counts, err)
	}
	rec, found, err := db.GetITSMSRConfig(t.Context())
	if err != nil || !found || rec.Version != 2 || rec.AuthKeyEnc == sealed {
		t.Fatalf("after rotation %+v %v", rec, err)
	}
	if plain, err := newCipher.Decrypt(rec.AuthKeyEnc); err != nil || plain != "itsm-credential" {
		t.Fatalf("new cipher reads %q %v", plain, err)
	}
	if _, err := db.SaveITSMSRConfig(t.Context(), ITSMSRConfigRecord{ConfigJSON: `{}`, AuthKeyEnc: sealed}, 1, nil); !errors.Is(err, ErrITSMSRConfigConflict) {
		t.Fatalf("stale save after rotation: %v", err)
	}
}

func TestIssueAPIKeyWritesSRAndLimitsTogether(t *testing.T) {
	db := openStoreForTest(t)
	t.Cleanup(func() { _ = db.Close() })
	ctx := t.Context()
	rpm := 30
	tokens := int64(1000)
	key := APIKeyRecord{ID: "key_sr_limits", Name: "k", KeyHash: "hash_sr_limits", Status: "active", Scopes: []string{"chat:completion"},
		SR: APIKeySR{Number: "SR-1", Status: APIKeySRVerified, CheckedAt: time.Now(),
			Fields:  []APIKeySRField{{Key: "purpose", Label: "활용 목적", Value: "요약"}},
			Applied: APIKeySRApplied{RPM: &rpm, MonthlyTokens: &tokens}}}
	note := "ITSM SR"
	err := db.IssueAPIKey(ctx, key, IssueAPIKeyOptions{
		Limits: &LimitTargetChange{RPM: &LimitRateValue{Value: rpm}, Monthly: &LimitQuotaValue{TokenLimit: tokens}, Note: &note},
		Actor:  "itsm_sr:SR-1", NewQuotaID: func() string { return "quota_sr_1" },
	})
	if err != nil {
		t.Fatal(err)
	}
	state, err := db.LimitTargetState(ctx, "api_key", key.ID)
	if err != nil {
		t.Fatal(err)
	}
	if state.RateOverride == nil || *state.RateOverride.RPM != 30 || state.RateOverride.UpdatedBy != "itsm_sr:SR-1" || len(state.Quotas) != 1 || state.Quotas[0].TokenLimit != 1000 {
		t.Fatalf("limits %+v %+v", state.RateOverride, state.Quotas)
	}
	keys, err := db.ListAPIKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got APIKeyPublic
	for _, k := range keys {
		if k.ID == key.ID {
			got = k
		}
	}
	if got.SRNumber != "SR-1" || got.SRStatus != APIKeySRVerified || len(got.SRFields) != 1 || got.SRApplied == nil || *got.SRApplied.RPM != 30 {
		t.Fatalf("listed SR %+v", got)
	}
	// Re-registering the key without an SR keeps the one it was issued under; a new
	// SR replaces it.
	key.SR = APIKeySR{}
	key.Name = "renamed"
	if err := db.UpsertAPIKey(ctx, key); err != nil {
		t.Fatal(err)
	}
	keys, _ = db.ListAPIKeys(ctx)
	for _, k := range keys {
		if k.ID == key.ID && (k.SRNumber != "SR-1" || k.Name != "renamed") {
			t.Fatalf("re-registration lost the SR: %+v", k)
		}
	}
	// A limit write that fails rolls the key back with it.
	bad := APIKeyRecord{ID: "key_sr_rollback", Name: "k", KeyHash: "hash_sr_rollback", Status: "active", SR: APIKeySR{Number: "SR-2"}}
	err = db.IssueAPIKey(ctx, bad, IssueAPIKeyOptions{Limits: &LimitTargetChange{Daily: &LimitQuotaValue{TokenLimit: 5}},
		NewQuotaID: func() string { return "quota_sr_1" }}) // duplicate quota id
	if err == nil {
		t.Fatal("duplicate quota id should fail")
	}
	keys, _ = db.ListAPIKeys(ctx)
	for _, k := range keys {
		if k.ID == bad.ID {
			t.Fatal("key must not exist when its limits failed")
		}
	}
}

func TestAPIKeySRDetailBounds(t *testing.T) {
	fields := make([]APIKeySRField, 30)
	for i := range fields {
		fields[i] = APIKeySRField{Key: "k", Label: "l", Value: strings.Repeat("값", 600)}
	}
	number, status, _, detail := encodeAPIKeySR(APIKeySR{Number: " " + strings.Repeat("S", 80) + " ", Status: APIKeySRVerified, Fields: fields})
	if len([]rune(number)) != 64 || status != APIKeySRVerified {
		t.Fatalf("number %q", number)
	}
	decoded, applied := decodeAPIKeySRDetail(detail)
	if len(decoded) != 20 || len([]rune(decoded[0].Value)) != 512 || applied != nil {
		t.Fatalf("decoded %d fields, value %d runes, applied %v", len(decoded), len([]rune(decoded[0].Value)), applied)
	}
	if n, s, c, d := encodeAPIKeySR(APIKeySR{Status: APIKeySRVerified}); n != "" || s != "" || c != "" || d != "" {
		t.Fatal("no SR number records nothing")
	}
}
