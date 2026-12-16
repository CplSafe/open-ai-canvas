package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	"yingce/backend/internal/imagebilling"
	"yingce/backend/internal/model"
)

var partnerSubmissionKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,96}$`)

type partnerTaskView struct {
	TaskID         string              `json:"taskId"`
	Kind           string              `json:"kind"`
	Model          string              `json:"model"`
	Status         model.TaskStatus    `json:"status"`
	Progress       int                 `json:"progress"`
	ResourceIDs    []string            `json:"resourceIds"`
	BillingOrderID string              `json:"billingOrderId"`
	Billing        *TaskBillingSummary `json:"billing"`
	Error          string              `json:"error,omitempty"`
	CreatedAt      time.Time           `json:"createdAt"`
	CompletedAt    *time.Time          `json:"completedAt,omitempty"`
}

// Both quote and submit must have a managed, capped order, even at a configured price of zero.
func partnerOrderValid(task *model.Task, order *model.BillingOrder) bool {
	if order == nil || order.UserID != task.UserID || order.TaskID != task.ID || order.AmountMicrocredits < 0 ||
		(order.Capability != "image" && order.Capability != "video") || task.Type != "canvas_"+order.Capability {
		return false
	}
	if order.BillingMode == imagebilling.Mode {
		return order.Capability == "image" && order.ImageMaxOutputImages == 1 && imagebilling.Validate(order.ImagePricing) == nil
	}
	return order.BillingMode == "fixed_request" || order.BillingMode == "per_second" || order.BillingMode == "token"
}

func bindPartnerOrder(task *model.Task, order *model.BillingOrder, a *taskAdmission) error {
	if !partnerOrderValid(task, order) {
		return BadAuthRequest("当前模型无法通过平台接口计费")
	}
	if order.AmountMicrocredits > a.MaxCharge {
		return &AppError{Status: 409, Code: 409, Reason: "quote_changed", Message: "当前报价超过确认上限，请重新报价"}
	}
	task.SubmissionHash = a.PartnerHash
	order.IdempotencyKey = "partner:" + task.ID
	return nil
}

func (s *Service) PartnerQuote(userID string, in PartnerGenerationRequest) (any, error) {
	if err := s.RequireFeature(FeatureCredits); err != nil {
		return nil, err
	}
	req, err := s.PartnerGenerationTask(userID, in)
	if err != nil {
		return nil, err
	}
	prepared := &creationTaskPreparation{}
	req.creationPrepare = prepared
	task, err := s.CreateTask(userID, req)
	if err != nil {
		return nil, err
	}
	order := prepared.Order
	if !partnerOrderValid(task, order) {
		return nil, BadAuthRequest("当前模型无法通过平台接口计费")
	}
	quote := map[string]any{"kind": in.Kind, "model": in.Model, "maxChargeMicrocredits": order.AmountMicrocredits, "billingMode": order.BillingMode}
	if order.BillingMode == imagebilling.Mode && (in.Size != "" || in.ImageResolution != "") {
		quote["estimatedChargeMicrocredits"] = order.AmountMicrocredits
	}
	return quote, nil
}

func partnerSubmissionIdentity(userID, key string, in PartnerGenerationRequest) (string, string, error) {
	if !partnerSubmissionKey.MatchString(key) {
		return "", "", BadAuthRequest("请提供 1–96 位字母、数字、下划线或短横线组成的 Idempotency-Key")
	}
	body, err := json.Marshal(in)
	if err != nil {
		return "", "", err
	}
	id := sha256.Sum256([]byte("partner:task:v1\x00" + userID + "\x00" + key))
	digest := sha256.Sum256(body)
	return "ptg_" + hex.EncodeToString(id[:16]), hex.EncodeToString(digest[:]), nil
}

func (s *Service) PartnerSubmit(userID, key string, in PartnerGenerationRequest, traceID, requestID string) (any, error) {
	if in.MaxChargeMicrocredits == nil || *in.MaxChargeMicrocredits < 0 {
		return nil, BadAuthRequest("请先报价并提交非负整数 maxChargeMicrocredits")
	}
	id, digest, err := partnerSubmissionIdentity(userID, key, in)
	if err != nil {
		return nil, err
	}
	// Replays after a price change must return the original order. A concurrent loser
	// re-reads after the native task + reservation transaction rolls back.
	existing := func() (*partnerTaskView, error) {
		saved, e := s.repo.TaskForUser(userID, id)
		if errors.Is(e, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		if e != nil {
			return nil, e
		}
		if saved.SubmissionHash != digest {
			return nil, &AppError{Status: 409, Code: 409, Reason: "idempotency_conflict", Message: "该提交标识已用于其他参数"}
		}
		return s.partnerTaskView(saved)
	}
	if saved, e := existing(); saved != nil || e != nil {
		return saved, e
	}
	if err := s.RequireFeature(FeatureCredits); err != nil {
		return nil, err
	}
	if err := s.RequireStorageWritable(userID); err != nil {
		return nil, err
	}
	req, err := s.PartnerGenerationTask(userID, in)
	if err != nil {
		return nil, err
	}
	req.TraceID, req.RequestID = traceID, requestID
	req.admission = &taskAdmission{ID: id, MaxCharge: *in.MaxChargeMicrocredits, PartnerHash: digest}
	task, err := s.CreateTask(userID, req)
	if err != nil {
		if saved, e := existing(); saved != nil || e != nil {
			return saved, e
		}
		return nil, err
	}
	return s.partnerTaskView(task)
}

func (s *Service) partnerTaskView(task *model.Task) (*partnerTaskView, error) {
	if !strings.HasPrefix(task.ID, "ptg_") || task.SubmissionHash == "" || task.BillingOrderID == "" {
		return nil, NotFound("任务不存在")
	}
	order, err := s.repo.BillingOrder(task.BillingOrderID)
	if err != nil {
		return nil, err
	}
	if order.UserID != task.UserID || order.TaskID != task.ID || order.IdempotencyKey != "partner:"+task.ID {
		return nil, NotFound("任务不存在")
	}
	ids := s.PartnerResultIDs(task)
	if task.Status == model.TaskStatusSucceeded && len(ids) == 0 {
		return nil, NewAppError(503, "作品暂不可读取，请稍后查询原任务")
	}
	if ids == nil {
		ids = []string{}
	}
	view := &partnerTaskView{TaskID: task.ID, Kind: order.Capability, Model: order.Model, Status: task.Status, Progress: task.Progress,
		ResourceIDs: ids, BillingOrderID: order.ID, Billing: taskBillingSummary(*order), CreatedAt: task.CreatedAt, CompletedAt: task.CompletedAt}
	if task.Status == model.TaskStatusFailed {
		view.Error = taskForOutput(*task).Error
	}
	return view, nil
}

func (s *Service) PartnerTask(ctx context.Context, userID, id string, cancel bool) (any, error) {
	task, err := s.repo.TaskForUser(userID, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, NotFound("任务不存在")
	}
	if err != nil {
		return nil, err
	}
	view, err := s.partnerTaskView(task)
	if err != nil || !cancel || view.Status == model.TaskStatusCancelled {
		return view, err
	}
	if view.Status != model.TaskStatusQueued && view.Status != model.TaskStatusRunning {
		return nil, NewAppError(409, "任务已结束，无法取消")
	}
	task, err = s.CancelTask(ctx, userID, id)
	if err != nil {
		return nil, NewAppError(409, "当前无法取消，请重新查询任务状态")
	}
	return s.partnerTaskView(task)
}
