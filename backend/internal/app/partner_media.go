package app

import (
	"encoding/json"
	"errors"
	"image"
	"mime/multipart"
	"strings"

	"yingce/backend/internal/assets"
	"yingce/backend/internal/model"

	"gorm.io/gorm"
)

// 仅根据文件内容识别类型和尺寸，上传沿用账号容量及每日配额。
func (s *Service) UploadPartnerImage(userID string, header *multipart.FileHeader) (*model.Resource, error) {
	if !partnerAccountID.MatchString(userID) || header == nil || header.Size <= 0 {
		return nil, BadAuthRequest("请上传一张参考图片")
	}
	file, err := header.Open()
	if err != nil {
		return nil, BadAuthRequest("无法读取上传图片")
	}
	defer file.Close()
	detected, err := detectUploadedMimeType(file)
	if err != nil || !partnerImageMIME(detected) {
		return nil, BadAuthRequest("仅支持 PNG、JPEG 或 WebP 图片")
	}
	cfg, format, err := image.DecodeConfig(file)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || detected != "image/"+format {
		return nil, BadAuthRequest("参考图片格式无效")
	}
	return s.UploadResourceFile(userID, "reference."+format, header.Size, "image", cfg.Width, cfg.Height, 0, file)
}

func partnerImageMIME(value string) bool {
	return value == "image/png" || value == "image/jpeg" || value == "image/webp"
}

func partnerMediaReady(resource *model.Resource) bool {
	return resource.Status == model.ResourceStatusReady && (resource.Kind == "image" || resource.Kind == "video") &&
		assets.InlineMediaType(resource.MimeType) && strings.HasPrefix(resource.MimeType, resource.Kind+"/")
}

func (s *Service) partnerMedia(userID, id string) (*model.Resource, error) {
	if !partnerAccountID.MatchString(userID) || id == "" || assets.ValidID(id) != id {
		return nil, BadAuthRequest("资源 ID 无效")
	}
	resource, err := s.repo.ResourceForUser(userID, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, NotFound("资源不存在或不可访问")
	}
	if err != nil {
		return nil, err
	}
	if !partnerMediaReady(resource) {
		return nil, NotFound("资源不存在或不可访问")
	}
	return resource, nil
}

func (s *Service) CheckPartnerImage(userID, id string) (*model.Resource, error) {
	resource, err := s.partnerMedia(userID, id)
	if err != nil {
		return nil, err
	}
	if !partnerImageMIME(resource.MimeType) {
		return nil, BadAuthRequest("参考图必须是 PNG、JPEG 或 WebP 图片")
	}
	return resource, nil
}

func (s *Service) PartnerMediaDelivery(userID, id, byteRange string) (*ResourceDelivery, error) {
	resource, err := s.partnerMedia(userID, id)
	if err != nil {
		return nil, err
	}
	// 服务端代理原件，避免客户端重定向时把平台凭据带到第三方。
	stream, err := s.openResourceRange(userID, resource, byteRange)
	if err != nil {
		return nil, NewAppError(503, "资源内容暂不可用")
	}
	return &ResourceDelivery{Resource: resource, Stream: stream, Access: &assets.ResourceAccess{
		RequestedVariant: assets.VariantOriginal, ActualVariant: assets.VariantOriginal, Delivery: assets.DeliveryProxy,
	}}, nil
}

// 只读主产物，避免把上游回显的参考图、缩略图和元数据当成生成结果。
func (s *Service) PartnerResultIDs(task *model.Task) []string {
	ids := []string{}
	if task == nil || !partnerAccountID.MatchString(task.UserID) || task.Status != model.TaskStatusSucceeded ||
		(task.Type != "canvas_image" && task.Type != "canvas_video") {
		return ids
	}
	var result map[string]any
	if json.Unmarshal([]byte(task.ResultJSON), &result) != nil {
		return ids
	}
	kind := strings.TrimPrefix(task.Type, "canvas_")
	outputs, _ := result[kind+"s"].([]any)
	if singular := result[kind]; singular != nil {
		outputs = append(outputs, singular)
	}
	candidates := make([]string, 0, len(outputs))
	for _, output := range outputs {
		if id := partnerOutputID(output); id != "" {
			candidates = append(candidates, id)
		}
	}
	resources, err := s.repo.ResourcesForUserIDs(task.UserID, candidates)
	if err != nil {
		return ids
	}
	owned := make(map[string]bool, len(resources))
	for _, resource := range resources {
		if resource.Kind == kind && partnerMediaReady(&resource) {
			owned[resource.ID] = true
		}
	}
	for _, id := range candidates {
		if owned[id] {
			ids = append(ids, id)
			delete(owned, id)
		}
	}
	return ids
}

func partnerOutputID(output any) string {
	if item, ok := output.(map[string]any); ok {
		if id, _ := item["resourceId"].(string); id != "" {
			return assets.ValidID(id)
		}
		for _, key := range []string{"storageKey", "url", "dataUrl"} {
			if raw, ok := item[key].(string); ok {
				if id := partnerOutputID(raw); id != "" {
					return id
				}
			}
		}
	}
	if raw, ok := output.(string); ok && (strings.HasPrefix(raw, "resource:") || strings.HasPrefix(raw, "/api/resources/")) {
		return assets.ResourceID(raw)
	}
	return ""
}
