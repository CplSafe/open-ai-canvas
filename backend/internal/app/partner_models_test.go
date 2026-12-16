package app

import (
	"encoding/json"
	"strings"
	"testing"

	"gorm.io/gorm"
	"yingce/backend/internal/model"
)

const partnerTestVideo = "doubao-seedance-2-0-mini-260615"

func partnerGenerationFixture(t *testing.T) (*Service, *gorm.DB, string) {
	t.Helper()
	s, db := newMediaRecoveryTestService(t)
	admin := &model.User{ID: "web-admin", Username: "admin", Role: model.UserRoleAdmin, Status: model.UserStatusActive}
	if err := db.Create(admin).Error; err != nil {
		t.Fatal(err)
	}
	user, err := s.EnsurePartnerUser("partner", "studio")
	if err != nil {
		t.Fatal(err)
	}
	channel := model.ModelChannel{ID: "private-channel", Name: "private-name", Scope: model.ChannelScopeSystem, Enabled: true,
		APIFormat: "openai", BaseURL: "https://private.example/v1", APIKey: "private-key", ModelsJSON: "[]"}
	if err := db.Create(&channel).Error; err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		key, kind string
		protocol  model.ChannelInterfaceType
		price     int64
	}{
		{seedream55Model, "image", model.ChannelInterfaceVolcengineArkImage, CreditScale},
		{partnerTestVideo, "video", model.ChannelInterfaceVolcengineArkVideo, 2 * CreditScale},
	} {
		_, err := s.SaveAdminChannelModel(admin, channel.ID, "", ChannelModelRequest{
			ModelKey: item.key, Capability: item.kind, Protocol: string(item.protocol),
			CapabilityConfig: DefaultModelCapabilityConfigForModel(string(item.protocol), item.key),
			PriceTiers: []ChannelModelPriceTierRequest{{
				Enabled: ptr(true), BillingMode: "fixed_request", PriceConfigured: true, UnitPriceMicrocredits: item.price,
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return s, db, user.ID
}

func TestPartnerModelsRespectAvailabilityAndHideChannels(t *testing.T) {
	s, db, uid := partnerGenerationFixture(t)
	if _, err := s.PartnerModels("web-admin"); err == nil {
		t.Fatal("accepted a web account")
	}
	catalog, err := s.PartnerModels(uid)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "private") || !strings.Contains(string(data), seedream55Model) || !strings.Contains(string(data), partnerTestVideo) {
		t.Fatalf("unexpected partner catalog %s", data)
	}
	if err := db.Model(&model.ChannelModel{}).Where("model_key = ?", seedream55Model).Update("enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	items, err := s.partnerModels(uid)
	if err != nil || len(items) != 1 || items[0].Model != partnerTestVideo || items[0].PriceTiers[0].UnitPriceMicrocredits != 2*CreditScale {
		t.Fatalf("catalog after disabling image model = %#v, %v", items, err)
	}
	for _, req := range []PartnerGenerationRequest{
		{Kind: "image", Model: seedream55Model, Prompt: "disabled"},
		{Kind: "image", Model: partnerTestVideo, Prompt: "mismatched"},
		{Kind: "video", Model: "private-channel::" + partnerTestVideo, Prompt: "spoofed"},
	} {
		if _, err := s.PartnerGenerationTask(uid, req); err == nil {
			t.Fatalf("accepted unavailable model %#v", req)
		}
	}
	if err := db.Model(&model.UserGroup{}).Where("code = ?", model.DefaultUserGroupCode).Update("all_channels", false).Error; err != nil {
		t.Fatal(err)
	}
	s.invalidateUserGroups()
	if items, err := s.partnerModels(uid); err != nil || len(items) != 0 {
		t.Fatalf("restricted group exposed channel %#v, %v", items, err)
	}
	if _, err := s.PartnerGenerationTask(uid, PartnerGenerationRequest{Kind: "video", Model: partnerTestVideo, Prompt: "hidden"}); err == nil {
		t.Fatal("accepted a hidden system channel")
	}
}

func TestPartnerModelOptionsRejectInvalidInput(t *testing.T) {
	for _, req := range []PartnerGenerationRequest{
		{Kind: "text", Model: seedream55Model, Prompt: "test"},
		{Kind: "image", Model: seedream55Model, Prompt: "   "},
		{Kind: "image", Model: seedream55Model, Prompt: strings.Repeat("猫", 8001)},
		{Kind: "image", Model: seedream55Model, Prompt: "test", Size: "99999x99999"},
		{Kind: "image", Model: seedream55Model, Prompt: "test", ImageResolution: "4k"},
		{Kind: "image", Model: seedream55Model, Prompt: "test", Watermark: ptr(false)},
		{Kind: "image", Model: seedream55Model, Prompt: "test", ReferenceImageIDs: []string{"https://example.com/a.png"}},
		{Kind: "image", Model: seedream55Model, Prompt: "test", ReferenceImageIDs: []string{"abc", "abc"}},
		{Kind: "video", Model: partnerTestVideo, Prompt: "test", Seconds: ptr(0)},
		{Kind: "video", Model: partnerTestVideo, Prompt: "test", Seconds: ptr(16)},
		{Kind: "video", Model: partnerTestVideo, Prompt: "test", ReferenceImageIDs: []string{"a", "b", "c"}},
		{Kind: "video", Model: partnerTestVideo, Prompt: "test", ImageResolution: "2k"},
	} {
		if _, err := req.options(); err == nil {
			t.Fatalf("accepted invalid %s request", req.Kind)
		}
	}
}

func TestPartnerModelTaskInputsAndQuotes(t *testing.T) {
	s, db, uid := partnerGenerationFixture(t)
	images := []model.Resource{
		{ID: "start", UserID: uid, Kind: "image", MimeType: "image/png", Width: 1280, Height: 720, Size: 5000, Status: model.ResourceStatusReady},
		{ID: "end", UserID: uid, Kind: "image", MimeType: "image/jpeg", Width: 1280, Height: 720, Size: 8000, Status: model.ResourceStatusReady},
		{ID: "foreign", UserID: "web-admin", Kind: "image", MimeType: "image/jpeg", Status: model.ResourceStatusReady},
	}
	if err := db.Create(&images).Error; err != nil {
		t.Fatal(err)
	}
	picture := PartnerGenerationRequest{Kind: "image", Model: seedream55Model, Prompt: "春日田野", Size: "16:9", ImageResolution: "1.5k"}
	movie := PartnerGenerationRequest{Kind: "video", Model: partnerTestVideo, Prompt: "缓慢推进", Seconds: ptr(4), Resolution: "480p", Size: "16:9", GenerateAudio: ptr(false), Watermark: ptr(true)}
	for _, tc := range []struct {
		req       PartnerGenerationRequest
		refs      []string
		operation string
		price     int64
	}{
		{picture, nil, "text_to_image", CreditScale},
		{picture, []string{"start", "end"}, "image_to_image", CreditScale},
		{movie, nil, "text_to_video", 2 * CreditScale},
		{movie, []string{"start"}, "image_to_video", 2 * CreditScale},
		{movie, []string{"start", "end"}, "image_to_video", 2 * CreditScale},
	} {
		tc.req.ReferenceImageIDs = tc.refs
		task, err := s.PartnerGenerationTask(uid, tc.req)
		if err != nil || task.Operation != tc.operation || task.Type != "canvas_"+tc.req.Kind {
			t.Fatalf("%s: task=%#v err=%v", tc.operation, task, err)
		}
		config := task.Input["config"].(map[string]any)
		if tc.req.Kind == "video" {
			if config["videoGenerateAudio"] != "false" || config["videoWatermark"] != "true" || config["videoSeconds"] != "4" || config["vquality"] != "480p" {
				t.Fatalf("wrong video settings %#v", config)
			}
			meta := task.Input["metadata"].(map[string]any)
			if (len(tc.refs) > 0 && meta["videoStartFrameNodeId"] != "start") || (len(tc.refs) == 2 && meta["videoEndFrameNodeId"] != "end") {
				t.Fatalf("wrong frame settings %#v", meta)
			}
		} else if config["size"] != "2048x1152" || config["imageResolution"] != "1.5k" || config["count"] != "1" {
			t.Fatalf("wrong image settings %#v", config)
		}
		quote, err := s.PartnerQuote(uid, tc.req)
		if err != nil || quote.(map[string]any)["maxChargeMicrocredits"] != tc.price {
			t.Fatalf("%s with %d references: quote=%v err=%v", tc.operation, len(tc.refs), quote, err)
		}
	}
	movie.ReferenceImageIDs = []string{"foreign"}
	if _, err := s.PartnerGenerationTask(uid, movie); err == nil {
		t.Fatal("accepted foreign image")
	}
}
