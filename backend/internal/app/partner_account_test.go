package app

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"yingce/backend/internal/model"
	"yingce/backend/internal/repository"
)

func partnerAccountFixture(t *testing.T) (*Service, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "partner.db")+"?_journal_mode=WAL&_busy_timeout=10000"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.User{}, &model.CreditAccount{}, &model.CreditLedgerEntry{}, &model.SystemSetting{}); err != nil {
		t.Fatal(err)
	}
	s := &Service{repo: repository.New(db)}
	s.platformDomain()
	if err := db.Create(&model.User{ID: "web", Username: "customer-1", Role: model.UserRoleAdmin, Status: model.UserStatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	return s, db
}

func checkPartnerAccountStatus(t *testing.T, err error, status int) {
	t.Helper()
	var appErr *AppError
	if !errors.As(err, &appErr) || appErr.Status != status {
		t.Fatalf("expected status %d, got %v", status, err)
	}
}

func TestPartnerAccountsIdentityIsolationAndDisabledAccess(t *testing.T) {
	s, db := partnerAccountFixture(t)
	for _, invalid := range []string{"", " x", "abc/def", "a:b", "a.b", strings.Repeat("1", 65)} {
		_, err := s.EnsurePartnerUser("partner", invalid)
		checkPartnerAccountStatus(t, err, 400)
		_, err = s.PartnerUser(invalid, "customer-1")
		checkPartnerAccountStatus(t, err, 400)
	}
	_, err := s.PartnerUser("partner", "customer-1")
	checkPartnerAccountStatus(t, err, 404)
	user, err := s.EnsurePartnerUser("partner", "customer-1")
	if err != nil || user.ID == "web" || user.Username == "customer-1" || user.PasswordHash != "" ||
		user.Email != "" || user.Phone != "" || user.Role != model.UserRoleUser || validateUsername(user.Username) == nil {
		t.Fatalf("unexpected web credentials or account: %+v, %v", user, err)
	}
	again, err := s.EnsurePartnerUser("partner", "customer-1")
	if err != nil || again.ID != user.ID {
		t.Fatalf("duplicate account: %+v %v", again, err)
	}
	other, err := s.EnsurePartnerUser("other", "customer-1")
	if err != nil || other.ID == user.ID {
		t.Fatalf("shared identity: %+v %v", other, err)
	}
	result, err := s.PartnerBalance(user.ID)
	if err != nil || result.(map[string]int64)["availableMicrocredits"] != 0 {
		t.Fatalf("unexpected signup grant: %v %v", result, err)
	}
	_, err = s.PartnerBalance("web")
	checkPartnerAccountStatus(t, err, 404)
	_, err = s.PartnerLedger("web", 10, 0)
	checkPartnerAccountStatus(t, err, 404)
	_, err = s.PartnerRecharge("partner", "web", "web-order", CreditScale)
	checkPartnerAccountStatus(t, err, 404)
	_, err = s.PartnerRecharge("other", user.ID, "cross-partner", CreditScale)
	checkPartnerAccountStatus(t, err, 404)
	if err := db.Model(user).Update("status", model.UserStatusDisabled).Error; err != nil {
		t.Fatal(err)
	}
	_, err = s.EnsurePartnerUser("partner", "customer-1")
	checkPartnerAccountStatus(t, err, 403)
	_, err = s.PartnerUser("partner", "customer-1")
	checkPartnerAccountStatus(t, err, 403)
	_, err = s.PartnerRecharge("partner", user.ID, "disabled", CreditScale)
	checkPartnerAccountStatus(t, err, 403)
	if err := db.Model(user).Updates(map[string]any{"status": model.UserStatusActive, "email": "web@example.org"}).Error; err != nil {
		t.Fatal(err)
	}
	_, err = s.PartnerUser("partner", "customer-1")
	checkPartnerAccountStatus(t, err, 404)
	var entries int64
	if err := db.Model(&model.CreditLedgerEntry{}).Count(&entries).Error; err != nil || entries != 0 {
		t.Fatalf("unexpected ledger writes: %d %v", entries, err)
	}
}

func TestPartnerRechargeConcurrentReplayConflictAndLedger(t *testing.T) {
	s, db := partnerAccountFixture(t)
	user, err := s.EnsurePartnerUser("partner", "alpha")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.EnsurePartnerUser("partner", "beta")
	if err != nil {
		t.Fatal(err)
	}
	const amount = 12*CreditScale + 34
	var group sync.WaitGroup
	receipts := make([]any, 12)
	for i := range receipts {
		group.Add(1)
		go func() {
			defer group.Done()
			result, err := s.PartnerRecharge("partner", user.ID, "same-order", amount)
			if err != nil {
				t.Errorf("concurrent grant %d: %v", i, err)
			}
			receipts[i] = result
		}()
	}
	group.Wait()
	status, err := s.PartnerRechargeStatus("partner", user.ID, "same-order")
	if err != nil || status.(partnerReceipt).AmountMicrocredits != amount || status.(partnerReceipt).AvailableAfterMicrocredits != amount {
		t.Fatalf("unexpected order: %v %v", status, err)
	}
	for i, receipt := range receipts {
		if receipt != status {
			t.Fatalf("mismatched receipt %d: %v vs %v", i, receipt, status)
		}
	}
	_, err = s.PartnerRecharge("partner", user.ID, "same-order", amount+1)
	checkPartnerAccountStatus(t, err, 409)
	_, err = s.PartnerRecharge("partner", other.ID, "same-order", amount)
	checkPartnerAccountStatus(t, err, 409)
	_, err = s.PartnerRechargeStatus("partner", other.ID, "same-order")
	checkPartnerAccountStatus(t, err, 404)
	_, err = s.PartnerRechargeStatus("partner", user.ID, "absent")
	checkPartnerAccountStatus(t, err, 404)
	for _, invalid := range []int64{0, -1, 1_000_000_000_001} {
		_, err = s.PartnerRecharge("partner", user.ID, "invalid", invalid)
		checkPartnerAccountStatus(t, err, 400)
	}
	_, err = s.PartnerRecharge("partner", user.ID, "not:an:order", amount)
	checkPartnerAccountStatus(t, err, 400)
	balance, err := s.PartnerBalance(user.ID)
	if err != nil || balance.(map[string]int64)["availableMicrocredits"] != amount || balance.(map[string]int64)["version"] != 1 {
		t.Fatalf("expected one grant, got %v %v", balance, err)
	}
	balance, err = s.PartnerBalance(other.ID)
	if err != nil || balance.(map[string]int64)["availableMicrocredits"] != 0 {
		t.Fatalf("cross-user grant: %v %v", balance, err)
	}
	if err := db.Create(&model.CreditLedgerEntry{ID: "reserve", UserID: user.ID, Type: model.CreditLedgerReserve,
		BillingOrderID: "billing-1", ActorUserID: "not-public", Note: "not-public", ChannelID: "not-public", ReservedDeltaMicrocredits: CreditScale}).Error; err != nil {
		t.Fatal(err)
	}
	page, err := s.PartnerLedger(user.ID, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	ledger := page.(partnerLedgerPage)
	if ledger.Total != 2 || len(ledger.Entries) != 2 {
		t.Fatalf("unexpected entries: %+v", ledger)
	}
	for _, row := range ledger.Entries {
		if row.ID == "reserve" {
			if row.Type != model.CreditLedgerReserve || row.BillingOrderID != "billing-1" || row.ReservedDeltaMicrocredits != CreditScale {
				t.Fatalf("missing reservation: %+v", row)
			}
		} else if row.Type != "recharge" || row.OrderID != "same-order" || row.ID != status.(partnerReceipt).LedgerID || row.AvailableDeltaMicrocredits != amount {
			t.Fatalf("missing grant: %+v", row)
		}
	}
	encoded, err := json.Marshal(ledger)
	if err != nil || strings.Contains(string(encoded), "not-public") || strings.Contains(string(encoded), user.ID) || strings.Contains(string(encoded), partnerGrantPrefix) {
		t.Fatalf("leaked internal fields: %s %v", encoded, err)
	}
	page, err = s.PartnerLedger(user.ID, 1, 1)
	if err != nil || len(page.(partnerLedgerPage).Entries) != 1 || page.(partnerLedgerPage).Total != 2 {
		t.Fatalf("unexpected ledger page: %v %v", page, err)
	}
	_, err = s.PartnerLedger(user.ID, 101, 0)
	checkPartnerAccountStatus(t, err, 400)
	if err := db.Create(&model.SystemSetting{Key: "feature_availability", ValueJSON: `{"creditsEnabled":false}`}).Error; err != nil {
		t.Fatal(err)
	}
	_, err = s.PartnerRecharge("partner", user.ID, "credits-off", amount)
	checkPartnerAccountStatus(t, err, 403)
}
