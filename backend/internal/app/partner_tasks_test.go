package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"yingce/backend/internal/model"
)

func TestPartnerAdmissionReplayCeilingBillingAndRefund(t *testing.T) {
	s, db, uid := partnerGenerationFixture(t)
	request := PartnerGenerationRequest{Kind: "image", Model: seedream55Model, Prompt: "山间小溪", Size: "1:1", ImageResolution: "2k"}
	submit := func(key string) (any, error) { return s.PartnerSubmit(uid, key, request, "trace", "request") }
	_, err := submit("one")
	checkPartnerAccountStatus(t, err, 400)
	cap := int64(0)
	request.MaxChargeMicrocredits = &cap
	_, err = submit("one")
	checkPartnerAccountStatus(t, err, 409)
	cap = CreditScale
	_, err = submit("one")
	checkPartnerAccountStatus(t, err, 402)
	var count int64
	if err = db.Model(&model.Task{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("task persisted before authorization: %d %v", count, err)
	}
	if _, err = s.PartnerRecharge("partner", uid, "credit-1", 4*CreditScale); err != nil {
		t.Fatal(err)
	}
	result, err := submit("one")
	if err != nil {
		t.Fatal(err)
	}
	first := result.(*partnerTaskView)
	if first.Billing.ReservedMicrocredits != CreditScale || first.Billing.ChargedMicrocredits != nil || first.Status != model.TaskStatusQueued {
		t.Fatalf("invalid reservation %+v", first)
	}
	again, err := submit("one")
	if err != nil || again.(*partnerTaskView).TaskID != first.TaskID {
		t.Fatalf("unexpected replay %v %v", again, err)
	}
	request.Prompt = "changed"
	_, err = submit("one")
	checkPartnerAccountStatus(t, err, 409)
	if err = db.Model(&model.BillingOrder{}).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("wrong order count %d %v", count, err)
	}
	other, err := s.EnsurePartnerUser("partner", "other")
	if err != nil {
		t.Fatal(err)
	}
	for _, cancel := range []bool{true, false} {
		_, err = s.PartnerTask(context.Background(), other.ID, first.TaskID, cancel)
		checkPartnerAccountStatus(t, err, 404)
	}
	check := func(available, reserved int64) {
		t.Helper()
		a, err := s.repo.CreditAccount(uid)
		if err != nil || a.AvailableMicrocredits != available || a.ReservedMicrocredits != reserved {
			t.Fatalf("balance = %+v, %v", a, err)
		}
	}
	check(3*CreditScale, CreditScale)
	canceled, err := s.PartnerTask(context.Background(), uid, first.TaskID, true)
	if err != nil || canceled.(*partnerTaskView).Status != model.TaskStatusCancelled {
		t.Fatalf("cancel %v %v", canceled, err)
	}
	check(4*CreditScale, 0)
	cap = 2 * CreditScale
	request = PartnerGenerationRequest{Kind: "video", Model: partnerTestVideo, Prompt: "云层移动", Size: "16:9", Resolution: "480p", Seconds: ptr(4), MaxChargeMicrocredits: &cap}
	result, err = submit("two")
	if err != nil {
		t.Fatal(err)
	}
	second := result.(*partnerTaskView)
	check(2*CreditScale, 2*CreditScale)
	running, err := s.repo.ClaimNextTask("partner-worker", time.Minute)
	if err != nil || running == nil || running.ID != second.TaskID {
		t.Fatalf("worker claim: %+v %v", running, err)
	}
	rejection := errors.New("upstream rejected request")
	if err := s.terminalCoordinator().handleExecutionFailure(running, rejection, false, false); !errors.Is(err, rejection) {
		t.Fatalf("terminal failure: %v", err)
	}
	check(4*CreditScale, 0)
	result, err = submit("two")
	if err != nil || result.(*partnerTaskView).Status != model.TaskStatusFailed || result.(*partnerTaskView).Billing.RefundedMicrocredits != cap {
		t.Fatalf("refund: %v %v", result, err)
	}
	result, err = submit("three")
	if err != nil {
		t.Fatal(err)
	}
	third := result.(*partnerTaskView)
	if err := s.repo.SettleBillingOrder(third.BillingOrderID, "test-provider-id"); err != nil {
		t.Fatal(err)
	}
	check(2*CreditScale, 0)
	result, err = s.PartnerTask(context.Background(), uid, third.TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	summary := result.(*partnerTaskView).Billing
	if summary.ChargedMicrocredits == nil || *summary.ChargedMicrocredits != cap {
		t.Fatalf("charge: %+v", summary)
	}
}
