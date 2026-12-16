package app

import (
	"testing"
	"yingce/backend/internal/model"
)

func TestArkPricingAdminRatesAndOrderFlow(t *testing.T) {
	s, db, uid := partnerGenerationFixture(t)
	admin, err := s.repo.User("web-admin")
	if err != nil {
		t.Fatal(err)
	}
	user, err := s.repo.User(uid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AdminArkPricing(user); err == nil {
		t.Fatal("user read pricing")
	}
	if _, err := s.UpdateArkPricing(user, ArkPricingInput{Enabled: true, YuanPerCredit: 0.01, Multiplier: 1}); err == nil {
		t.Fatal("user changed pricing")
	}
	for _, table := range []any{&model.ChannelModel{}, &model.ChannelModelPriceTier{}} {
		if err := db.Model(table).Where("billing_mode = ?", "fixed_request").Update("unit_price_microcredits", 0).Error; err != nil {
			t.Fatal(err)
		}
	}
	before, err := s.AdminArkPricing(admin)
	if err != nil || before.Enabled || before.Revision != 0 || before.YuanPerCredit != 0.01 {
		t.Fatalf("before: %+v %v", before, err)
	}
	v, err := s.InitializeArkPricing()
	if err != nil || len(v.Models) != 2 || !v.Models[0].Managed || !v.Models[1].Managed || v.Revision != 1 {
		t.Fatalf("init: %+v %v", v, err)
	}
	if _, err := s.InitializeArkPricing(); err == nil {
		t.Fatal("repeated init reset settings")
	}
	verify := func(req PartnerGenerationRequest, want int64) {
		t.Helper()
		q, err := s.PartnerQuote(uid, req)
		if err != nil || q.(map[string]any)["maxChargeMicrocredits"] != want {
			t.Fatalf("want %d: %+v %v", want, q, err)
		}
	}
	img := PartnerGenerationRequest{Kind: "image", Model: seedream55Model, Size: "16:9", ImageResolution: "1.5k", Prompt: "小船"}
	video := PartnerGenerationRequest{Kind: "video", Model: arkMiniKey, Size: "16:9", Seconds: ptr(5), Resolution: "720p", Prompt: "小船"}
	verify(img, 13*CreditScale)
	verify(video, 273_240_000)
	req := v.ArkPricingInput
	req.YuanPerCredit = 0.02
	req.Multiplier = 1.5
	v, err = s.UpdateArkPricing(admin, req)
	if err != nil || v.Revision != 2 || !v.Models[0].Managed || !v.Models[1].Managed {
		t.Fatalf("update: %+v %v", v, err)
	}
	verify(img, 9_750_000)
	verify(video, 204_930_000)
	items, err := arkModels(s.repo, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range items {
		cost := m.PriceTiers[0].CostPricing
		if !cost.Configured || m.Capability == "image" && cost.ImagePricing.InputPriceMicrocredits != 2_500_000 || m.Capability == "video" && cost.OutputTokenPriceMicrocredits != 1_150_000_000 {
			t.Fatalf("cost includes markup: %+v", cost)
		}
	}
	_, err = s.UpdateArkPricing(admin, req)
	checkPartnerAccountStatus(t, err, 409)
	verify(img, 9_750_000)
	// The channel editor can override a managed model, including during a later rollback.
	if err := db.Model(&model.ChannelModelPriceTier{}).Where("billing_mode = ?", "token").Update("output_token_price_microcredits", 1_000_000_000).Error; err != nil {
		t.Fatal(err)
	}
	req = v.ArkPricingInput
	req.Enabled = false
	v, err = s.UpdateArkPricing(admin, req)
	if err != nil || v.Models[0].Managed || v.Models[1].Managed {
		t.Fatalf("disable: %+v %v", v, err)
	}
	verify(img, 0)
	verify(video, 118_800_000)
	req = v.ArkPricingInput
	req.Enabled = true
	v, err = s.UpdateArkPricing(admin, req)
	if err != nil {
		t.Fatal(err)
	}
	verify(img, 9_750_000)
	verify(video, 118_800_000)
	var count int64
	if err := db.Model(&model.AdminAuditEvent{}).Where("action = ?", "ark_pricing.update").Count(&count).Error; err != nil || count != 4 {
		t.Fatalf("audit %d %v", count, err)
	}
}

func TestArkPricingPreservesManualAndInvalidRates(t *testing.T) {
	s, _, _ := partnerGenerationFixture(t)
	v, err := s.InitializeArkPricing()
	if err != nil || len(v.Models) != 2 || v.Models[0].Managed || v.Models[1].Managed {
		t.Fatalf("adopted custom prices %+v %v", v, err)
	}
	admin, err := s.repo.User("web-admin")
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]float64{{0, 1}, {-1, 1}, {0.000001, 1}, {0.0001, 100}, {0.1234567, 1}, {1, 0}, {1, 0.12345}, {1, 101}} {
		_, err = s.UpdateArkPricing(admin, ArkPricingInput{Enabled: true, YuanPerCredit: pair[0], Multiplier: pair[1], Revision: 1})
		checkPartnerAccountStatus(t, err, 400)
	}
	p := ArkPricingInput{YuanPerCredit: 0.03, Multiplier: 1.1}
	if got := p.convert(130_000, true); got != 4_766_667 {
		t.Fatalf("precision=%d", got)
	}
}
