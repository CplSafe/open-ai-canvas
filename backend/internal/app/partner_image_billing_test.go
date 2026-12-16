package app

import (
	"context"
	"testing"

	"yingce/backend/internal/imagebilling"
	"yingce/backend/internal/model"
	"yingce/backend/internal/protocol"
)

func TestPartnerSeedreamBillingAndRepricing(t *testing.T) {
	s, db, uid := partnerGenerationFixture(t)
	var cm model.ChannelModel
	if err := db.First(&cm, "model_key = ?", seedream55Model).Error; err != nil {
		t.Fatal(err)
	}
	var tier model.ChannelModelPriceTier
	if err := db.First(&tier, "channel_model_id = ?", cm.ID).Error; err != nil {
		t.Fatal(err)
	}
	tier.BillingMode, tier.UnitPriceMicrocredits = imagebilling.Mode, 0
	tier.ImagePricing = &model.ImagePricing{InputPriceMicrocredits: 5 * CreditScale, OutputTiers: []model.ImagePriceTier{
		{MaxPixels: 2_610_000, UnitPriceMicrocredits: 13 * CreditScale},
		{MaxPixels: 4_630_000, UnitPriceMicrocredits: 23 * CreditScale},
		{MaxPixels: 8_300_000, UnitPriceMicrocredits: 52 * CreditScale},
	}}
	if err := db.Save(&tier).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&cm).Updates(map[string]any{"billing_mode": imagebilling.Mode, "unit_price_microcredits": 0}).Error; err != nil {
		t.Fatal(err)
	}
	items, err := s.partnerModels(uid)
	if err != nil {
		t.Fatal(err)
	}
	var price *model.ImagePricing
	for _, item := range items {
		if item.Model == seedream55Model && item.PriceTiers[0].BillingMode == imagebilling.Mode {
			price = item.PriceTiers[0].ImagePricing
		}
	}
	if price == nil || price.InputPriceMicrocredits != 5*CreditScale || len(price.OutputTiers) != 3 || price.OutputTiers[1].UnitPriceMicrocredits != 23*CreditScale {
		t.Fatalf("incorrect image price catalog: %+v", price)
	}
	if err := db.Create(&model.Resource{ID: "reference", UserID: uid, Kind: "image", MimeType: "image/png", Width: 1280, Height: 720, Size: 5000, Status: model.ResourceStatusReady}).Error; err != nil {
		t.Fatal(err)
	}
	req := PartnerGenerationRequest{Kind: "image", Model: seedream55Model, Prompt: "一只纸船", Size: "16:9", ImageResolution: "1.5k"}
	assertQuote := func(want int64) {
		t.Helper()
		value, err := s.PartnerQuote(uid, req)
		if err != nil {
			t.Fatal(err)
		}
		quote := value.(map[string]any)
		if quote["billingMode"] != imagebilling.Mode || quote["maxChargeMicrocredits"] != want || quote["estimatedChargeMicrocredits"] != want {
			t.Fatalf("wrong %s quote with %d references: %+v, expected %d", req.ImageResolution, len(req.ReferenceImageIDs), quote, want)
		}
	}
	assertQuote(13 * CreditScale)
	req.ReferenceImageIDs = []string{"reference"}
	assertQuote(18 * CreditScale)
	req.ImageResolution = "2k"
	assertQuote(28 * CreditScale)
	if _, err := s.PartnerRecharge("partner", uid, "credit", 28*CreditScale); err != nil {
		t.Fatal(err)
	}
	cap := int64(28 * CreditScale)
	req.MaxChargeMicrocredits = &cap
	agentRequest, err := s.PartnerGenerationTask(uid, req)
	if err != nil {
		t.Fatal(err)
	}
	agentRequest.admission = &taskAdmission{ID: "agent-trial", MaxCharge: cap}
	if _, err := s.CreateTask(uid, agentRequest); err == nil || err.Error() != "Agent 暂不支持当前模型计费方式" {
		t.Fatalf("unexpected Agent admission: %v", err)
	}
	submit := func(key string) *partnerTaskView {
		t.Helper()
		view, err := s.PartnerSubmit(uid, key, req, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return view.(*partnerTaskView)
	}
	cancelled := submit("cancel")
	if _, err := s.PartnerTask(context.Background(), uid, cancelled.TaskID, true); err != nil {
		t.Fatal(err)
	}
	task := submit("image")
	order, err := s.repo.BillingOrder(task.BillingOrderID)
	if err != nil || order.ReservedAmountMicrocredits != cap || !order.ChargeLimitSet || order.ChargeLimitMicrocredits != cap {
		t.Fatalf("missing reservation or charge limit: %+v, %v", order, err)
	}
	// The pending task keeps the old snapshot. An increased tariff requires a fresh authorization.
	tier.ImagePricing.OutputTiers[0].UnitPriceMicrocredits = 20 * CreditScale
	tier.ImagePricing.OutputTiers[1].UnitPriceMicrocredits = 30 * CreditScale
	tier.PriceVersion++
	if err := db.Save(&tier).Error; err != nil {
		t.Fatal(err)
	}
	assertQuote(35 * CreditScale)
	_, err = s.PartnerSubmit(uid, "new", req, "", "")
	checkPartnerAccountStatus(t, err, 409)
	// A smaller delivered image releases the difference even after an admin price edit.
	ctx := context.WithValue(context.Background(), providerAnalyticsKey{}, providerAnalyticsContext{Service: s, BillingOrderID: order.ID})
	request := protocol.GenerationRequest{Images: []protocol.MediaReference{{}}}
	result := &protocol.Result{Images: []protocol.MediaReference{{Metadata: map[string]any{"size": "2048x1152"}}}, Usage: map[string]any{"input_images": 1, "generated_images": 1}}
	if err := recordProtocolImageUsage(ctx, canvasGenerationInput{Mode: "image"}, request, result); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.repo.SettleBillingOrder(order.ID, "receipt"); err != nil {
			t.Fatal(err)
		}
	}
	again := submit("image")
	if again.TaskID != task.TaskID || again.Billing.ChargedMicrocredits == nil || *again.Billing.ChargedMicrocredits != 18*CreditScale || again.Billing.RefundedMicrocredits != 10*CreditScale {
		t.Fatalf("wrong settlement after repricing: %+v", again.Billing)
	}
	account, err := s.repo.CreditAccount(uid)
	if err != nil || account.ReservedMicrocredits != 0 || account.AvailableMicrocredits != 10*CreditScale {
		t.Fatalf("wrong balance: %+v, %v", account, err)
	}

	// A successful output outside the authorized tier requires reconciliation, never an extra debit.
	req.ImageResolution, req.ReferenceImageIDs, cap = "1k", nil, 20*CreditScale
	if _, err := s.PartnerRecharge("partner", uid, "fund-small", 40*CreditScale); err != nil {
		t.Fatal(err)
	}
	small := submit("small")
	usage := &model.ImageBillingUsage{Outputs: []model.ImageOutputUsage{{Width: 2048, Height: 2048}}, Source: "provider"}
	if err := s.repo.RecordImageBillingUsage(small.BillingOrderID, usage); err != nil {
		t.Fatal(err)
	}
	if err := s.repo.SettleBillingOrder(small.BillingOrderID, "overrun"); err == nil {
		t.Fatal("unexpectedly settled an unauthorized price tier")
	}
	account, err = s.repo.CreditAccount(uid)
	if err != nil || account.ReservedMicrocredits != cap || account.AvailableMicrocredits != 30*CreditScale {
		t.Fatalf("overrun changed balance: %+v, %v", account, err)
	}
}

func TestImageBillingUsesExactSeedreamPresetsOnly(t *testing.T) {
	item := &model.ChannelModel{ModelKey: seedream55Model, Protocol: model.ChannelInterfaceVolcengineArkImage}
	tier := &model.ChannelModelPriceTier{ProviderModelKey: seedream55Model}
	pricing := &model.ImagePricing{InputPriceMicrocredits: 5, OutputTiers: []model.ImagePriceTier{
		{MaxPixels: 2_610_000, UnitPriceMicrocredits: 13},
		{MaxPixels: 4_630_000, UnitPriceMicrocredits: 23},
		{MaxPixels: 8_300_000, UnitPriceMicrocredits: 52},
	}}
	for _, preset := range seedream55ImagePresets() {
		want := int64(18)
		if preset.Tier == "2k" {
			want = 28
		}
		got, err := reserveChannelImage(item, tier, ModelRequestIntent{Options: map[string]any{"size": preset.Size}}, pricing, 1, 1, 10_000)
		if err != nil || got != want {
			t.Fatalf("wrong reservation for %s: got %d, want %d, %v", preset.Size, got, want, err)
		}
	}
	for _, opts := range []map[string]any{nil, {"size": "auto"}, {"size": "16:9"}, {"size": "2048x1152", "layerDecomposition": true}} {
		if got, err := reserveChannelImage(item, tier, ModelRequestIntent{Options: opts}, pricing, 1, 1, 10_000); err != nil || got != 57 {
			t.Fatalf("variable output must reserve the largest tier: got %d, %v", got, err)
		}
	}
}
