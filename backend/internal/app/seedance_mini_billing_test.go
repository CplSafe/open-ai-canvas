package app

import (
	"encoding/json"
	"testing"

	"yingce/backend/internal/model"
)

func TestSeedanceMiniVideoEstimate(t *testing.T) {
	for _, tc := range []struct {
		name, resolution                   string
		outputSeconds, inputMillis, tokens int64
	}{
		{"480p text", "480p", 5, 0, 50_220},
		{"720p text", "720p", 5, 0, 108_000},
		{"480p short reference", "480p", 5, 2_000, 90_396},
		{"720p short reference", "720p", 5, 2_000, 194_400},
		{"720p long reference", "720p", 5, 8_500, 291_600},
		{"720p longest output", "720p", 15, 3_000, 540_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := map[string]any{"config": map[string]any{
				"providerModelKey": "doubao-seedance-2-0-mini-260615", "videoSeconds": tc.outputSeconds, "vquality": tc.resolution, "size": "16:9",
			}}
			if tc.inputMillis > 0 {
				input["referenceVideos"] = []any{map[string]any{"durationMs": tc.inputMillis}}
			}
			got := estimateTaskBillingTokens(input, "video")
			if got.Err != nil || got.Video.FormulaTokens != tc.tokens || got.Video.ReferenceSeconds != float64(tc.inputMillis)/1000 || got.OutputTokens != (tc.tokens*110+99)/100 {
				t.Fatalf("estimate=%+v error=%v, want %d formula tokens", got.Video, got.Err, tc.tokens)
			}
			if tc.inputMillis > 0 {
				without := referenceVideoBillingEstimate(&model.ChannelModel{}, "video", got)
				delete(input, "referenceVideos")
				textOnly := estimateTaskBillingTokens(input, "video")
				if without.Video.FormulaTokens != textOnly.Video.FormulaTokens || without.OutputTokens != textOnly.OutputTokens {
					t.Fatalf("disabled reference billing includes reference minimum: %+v", without.Video)
				}
			}
		})
	}
}

func TestSeedanceMiniVideoUsageSettlement(t *testing.T) {
	for _, tc := range []struct {
		name, usage    string
		output, charge int64
	}{
		{"refund excess reserve", `{"usage":{"completion_tokens":108900,"total_tokens":108900}}`, 108_900, 250_470_000},
		{"honor authorized ceiling", `{"usage":{"completion_tokens":125000,"total_tokens":125000}}`, 125_000, 273_240_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, db, channel, cm, _ := newVideoTokenQuoteFixture(t)
			if err := db.AutoMigrate(&model.ApiCallLog{}); err != nil {
				t.Fatal(err)
			}
			const provider = "doubao-seedance-2-0-mini-260615"
			profile, err := json.Marshal(DefaultModelCapabilityConfigForModel(string(cm.Protocol), provider))
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&model.ChannelModel{}).Where("id = ?", cm.ID).Updates(map[string]any{"provider_model_key": provider, "capability_config_json": string(profile), "reference_video_billing": true}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Model(&model.ChannelModelPriceTier{}).Where("channel_model_id = ?", cm.ID).Updates(map[string]any{
				"provider_model_key": provider, "output_token_price_microcredits": int64(2_300_000_000), "reference_video_output_token_price_microcredits": int64(1_400_000_000),
			}).Error; err != nil {
				t.Fatal(err)
			}
			intent := ModelRequestIntent{Capability: "video", Options: map[string]any{"vquality": "720p", "size": "16:9", "videoSeconds": 5}}
			reference := intent
			reference.Operation = "reference_to_video"
			reference.Inputs = map[string]int{"video": 1}
			reference.ReferenceVideoDurationsMs = []int64{2000}
			refQuote, err := svc.QuoteChannelModel(testGroupUserID(svc), ChannelModelQuoteRequest{ChannelID: channel.ID, ModelKey: cm.ModelKey, Intent: reference})
			if err != nil {
				t.Fatal(err)
			}
			// 9 billable seconds × 21,600 tokens/s × 110% reserve × 1,400 credits/M.
			if refQuote.AmountMicrocredits != 299_376_000 || refQuote.ReferenceVideo == nil || refQuote.ReferenceVideo.ReferenceSeconds != 2 || !refQuote.ReferenceVideo.Billed {
				t.Fatalf("incorrect reference price or metadata: %+v", refQuote)
			}
			const initial = 1_000_000_000
			if err := db.Model(&model.CreditAccount{}).Where("user_id = ?", "quote-user").Update("available_microcredits", initial).Error; err != nil {
				t.Fatal(err)
			}
			quote, err := svc.QuoteChannelModel(testGroupUserID(svc), ChannelModelQuoteRequest{ChannelID: channel.ID, ModelKey: cm.ModelKey, Intent: intent})
			if err != nil {
				t.Fatal(err)
			}
			assertVideoTokenQuote(t, quote, 273_240_000)
			input := quoteInput(intent, cm.ModelKey)
			input["config"].(map[string]any)["channelId"] = channel.ID
			resolved, err := svc.resolveSystemChannelModelSelection(testGroupAccess(svc), input, "canvas_video", "")
			if err != nil {
				t.Fatal(err)
			}
			order, err := svc.taskBillingOrder("quote-user", &model.Task{ID: "mini-video", Type: "canvas_video"}, resolved)
			if err != nil {
				t.Fatal(err)
			}
			if order.AmountMicrocredits != quote.AmountMicrocredits {
				t.Fatalf("inconsistent reservation %+v", order)
			}
			order.ChargeLimitSet, order.ChargeLimitMicrocredits = true, quote.AmountMicrocredits
			if err := svc.repo.ReserveBillingOrder(order); err != nil {
				t.Fatal(err)
			}
			// A price edit during generation must not alter this order.
			if err := db.Model(&model.ChannelModelPriceTier{}).Where("channel_model_id = ?", cm.ID).Update("output_token_price_microcredits", 1).Error; err != nil {
				t.Fatal(err)
			}
			log := &model.ApiCallLog{ID: "mini-poll", BillingOrderID: order.ID, Capability: "video", Path: "/api/v3/contents/generations/tasks/mini", Status: model.ApiCallStatusSucceeded}
			svc.EnrichAPICallLog(log, []byte(tc.usage))
			if err := db.Create(log).Error; err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if err := svc.SettleBilling(order.ID, "mini"); err != nil {
					t.Fatal(err)
				}
			}
			got, err := svc.repo.BillingOrder(order.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != model.BillingStatusSettled || got.UsageSource != "provider" || !got.UsageAvailable || got.OutputTokens != tc.output || got.ActualAmountMicrocredits != tc.charge || got.RefundedAmountMicrocredits != quote.AmountMicrocredits-tc.charge {
				t.Fatalf("wrong provider settlement: %+v", got)
			}
			account, err := svc.repo.CreditAccount("quote-user")
			if err != nil || account.AvailableMicrocredits != initial-tc.charge || account.ReservedMicrocredits != 250_000 {
				t.Fatalf("incorrect balance after repeated settlement: %+v, err=%v", account, err)
			}
		})
	}
}
