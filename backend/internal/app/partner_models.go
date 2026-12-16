package app

import (
	"slices"
	"strings"
	"unicode/utf8"

	"yingce/backend/internal/assets"
	"yingce/backend/internal/canvas/contract"
	"yingce/backend/internal/imagebilling"
	"yingce/backend/internal/model"
)

// PartnerGenerationRequest 只接收创作意图。渠道、计价、资源元数据和实际执行参数由服务端决定。
type PartnerGenerationRequest struct {
	Kind                  string   `json:"kind"`
	Model                 string   `json:"model"`
	Prompt                string   `json:"prompt"`
	Size                  string   `json:"size,omitempty"`
	ImageResolution       string   `json:"imageResolution,omitempty"`
	Seconds               *int     `json:"seconds,omitempty"`
	Resolution            string   `json:"resolution,omitempty"`
	GenerateAudio         *bool    `json:"generateAudio,omitempty"`
	Watermark             *bool    `json:"watermark,omitempty"`
	ReferenceImageIDs     []string `json:"referenceImageIds,omitempty"`
	MaxChargeMicrocredits *int64   `json:"maxChargeMicrocredits,omitempty"`
}

type partnerModel struct {
	Kind       string             `json:"kind"`
	Model      string             `json:"model"`
	PriceTiers []partnerPriceTier `json:"priceTiers"`
	channelID  string
}

type partnerPriceTier struct {
	Selector                     map[string]string   `json:"selector,omitempty"`
	BillingMode                  string              `json:"billingMode"`
	UnitPriceMicrocredits        int64               `json:"unitPriceMicrocredits"`
	InputTokenPriceMicrocredits  int64               `json:"inputTokenPriceMicrocredits,omitempty"`
	OutputTokenPriceMicrocredits int64               `json:"outputTokenPriceMicrocredits,omitempty"`
	ImagePricing                 *model.ImagePricing `json:"imagePricing,omitempty"`
}

func (s *Service) PartnerModels(userID string) (any, error) {
	items, err := s.partnerModels(userID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": items, "microcreditsPerCredit": CreditScale}, nil
}

func (s *Service) partnerModels(userID string) ([]partnerModel, error) {
	user, err := s.repo.User(userID)
	if _, err := checkPartnerAccount(user, "", err); err != nil {
		return nil, err
	}
	access, err := s.userGroupAccessForUser(user)
	if err != nil {
		return nil, err
	}
	catalog, err := s.publicSystemChannelCatalog(access, nil)
	if err != nil {
		return nil, err
	}
	// 同名模型按后台顺序选当前账号可用的第一个渠道。目录、报价和提交共用这一选择。
	items := make([]partnerModel, 0)
	seen := make(map[string]bool)
	for _, channel := range catalog {
		for _, m := range channel.Models {
			if !m.Available || seen[m.ModelKey] {
				continue
			}
			image := m.Capability == "image" && model.IsVolcengineArkImageProtocol(m.Protocol) && m.ModelKey == seedream55Model
			video := m.Capability == "video" && model.IsVolcengineArkVideoProtocol(m.Protocol) && strings.HasPrefix(m.ModelKey, "doubao-seedance-")
			if !image && !video {
				continue
			}
			item := partnerModel{Model: m.ModelKey, Kind: m.Capability, channelID: channel.ID}
			for _, tier := range m.PriceTiers {
				switch tier.BillingMode {
				case imagebilling.Mode:
					if !image || imagebilling.Validate(tier.ImagePricing) != nil {
						continue
					}
					item.PriceTiers = append(item.PriceTiers, partnerPriceTier{
						Selector: tier.Selector, BillingMode: tier.BillingMode, ImagePricing: tier.ImagePricing,
					})
				case "fixed_request", "per_second", "token":
					item.PriceTiers = append(item.PriceTiers, partnerPriceTier{
						Selector: tier.Selector, BillingMode: tier.BillingMode, UnitPriceMicrocredits: tier.UnitPriceMicrocredits,
						InputTokenPriceMicrocredits: tier.InputTokenPriceMicrocredits, OutputTokenPriceMicrocredits: tier.OutputTokenPriceMicrocredits,
					})
				}
			}
			if len(item.PriceTiers) > 0 {
				items = append(items, item)
				seen[m.ModelKey] = true
			}
		}
	}
	return items, nil
}

func (req PartnerGenerationRequest) options() (contract.Options, error) {
	var options contract.Options
	if strings.TrimSpace(req.Prompt) == "" || utf8.RuneCountInString(req.Prompt) > 8000 || strings.ContainsRune(req.Prompt, 0) {
		return options, BadAuthRequest("prompt 必须是 1–8000 个有效字符")
	}
	if req.Model == "" {
		return options, BadAuthRequest("请从模型列表选择 model")
	}
	switch req.Kind {
	case "image":
		if req.Seconds != nil || req.Resolution != "" || req.GenerateAudio != nil || req.Watermark != nil {
			return options, BadAuthRequest("图片任务不能携带视频参数")
		}
		if len(req.ReferenceImageIDs) > 10 {
			return options, BadAuthRequest("图片任务最多支持 10 张参考图")
		}
		options.Count = ptr(1)
		if req.Size != "" || req.ImageResolution != "" {
			ratio := firstNonEmpty(req.Size, "1:1")
			tier := strings.ToLower(firstNonEmpty(req.ImageResolution, "2k"))
			for _, preset := range seedream55ImagePresets() {
				if preset.Ratio == ratio && preset.Tier == tier {
					options.Size, options.ImageResolution = &preset.Size, &tier
					break
				}
			}
			if options.Size == nil {
				return options, BadAuthRequest("图片比例或清晰度不受支持")
			}
		}
	case "video":
		if req.ImageResolution != "" {
			return options, BadAuthRequest("视频任务请使用 resolution")
		}
		if len(req.ReferenceImageIDs) > 2 {
			return options, BadAuthRequest("视频任务最多支持首帧和尾帧两张图片")
		}
		if req.Seconds != nil {
			if *req.Seconds < 4 || *req.Seconds > 15 {
				return options, BadAuthRequest("seconds 必须为 4–15 的整数")
			}
			options.DurationSeconds = ptr(float64(*req.Seconds))
		}
		if req.Size != "" {
			if !slices.Contains([]string{"adaptive", "21:9", "16:9", "4:3", "1:1", "3:4", "9:16"}, req.Size) {
				return options, BadAuthRequest("不支持的视频比例")
			}
			options.Size = &req.Size
		}
		if req.Resolution != "" {
			if req.Resolution != "480p" && req.Resolution != "720p" && req.Resolution != "1080p" {
				return options, BadAuthRequest("不支持的视频分辨率")
			}
			options.Resolution = &req.Resolution
		}
		options.GenerateAudio, options.Watermark = req.GenerateAudio, req.Watermark
	default:
		return options, BadAuthRequest("kind 必须是 image 或 video")
	}
	seen := make(map[string]bool)
	for _, id := range req.ReferenceImageIDs {
		if id == "" || assets.ValidID(id) != id || seen[id] {
			return options, BadAuthRequest("参考图片 ID 无效或重复")
		}
		seen[id] = true
	}
	return options, nil
}

func (s *Service) PartnerGenerationTask(userID string, req PartnerGenerationRequest) (CreateTaskRequest, error) {
	options, err := req.options()
	if err != nil {
		return CreateTaskRequest{}, err
	}
	items, err := s.partnerModels(userID)
	if err != nil {
		return CreateTaskRequest{}, err
	}
	var channelID string
	for _, item := range items {
		if item.Kind == req.Kind && item.Model == req.Model {
			channelID = item.channelID
			break
		}
	}
	if channelID == "" {
		return CreateTaskRequest{}, InvalidModelSelection("请从模型列表选择可用的图片或视频模型")
	}
	config := options.TaskConfig()
	config["channelId"], config["model"], config["channelModelKey"] = channelID, req.Model, req.Model
	metadata := map[string]any{"source": "partner"}
	prompt := strings.TrimSpace(req.Prompt)
	input := map[string]any{"mode": req.Kind, "prompt": prompt, "config": config, "metadata": metadata}
	operation := "text_to_" + req.Kind
	if len(req.ReferenceImageIDs) > 0 {
		operation = "image_to_" + req.Kind
		refs := make([]any, 0, len(req.ReferenceImageIDs))
		for i, id := range req.ReferenceImageIDs {
			image, err := s.CheckPartnerImage(userID, id)
			if err != nil {
				return CreateTaskRequest{}, err
			}
			ref := map[string]any{
				"id": image.ID, "storageKey": "resource:" + image.ID, "type": image.MimeType,
				"mimeType": image.MimeType, "width": image.Width, "height": image.Height, "bytes": image.Size,
			}
			if req.Kind == "video" {
				if i == 0 {
					ref["role"], metadata["videoStartFrameNodeId"] = "first_frame", image.ID
				} else {
					ref["role"], metadata["videoEndFrameNodeId"] = "last_frame", image.ID
				}
			}
			refs = append(refs, ref)
		}
		input["referenceImages"] = refs
	}
	if req.Kind == "video" {
		metadata["videoEditOperation"] = operation
	}
	// CreateTask 仍按当前分组、模型能力与价格档执行完整准入。
	return CreateTaskRequest{Type: "canvas_" + req.Kind, Operation: operation, Prompt: prompt, Model: req.Model, Input: input}, nil
}
