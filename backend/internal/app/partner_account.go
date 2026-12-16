package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	"yingce/backend/internal/model"
	"yingce/backend/internal/repository"
)

var (
	partnerAccountKey = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
	partnerAccountID  = regexp.MustCompile("^pt_[0-9a-f]{32}$")
)

func partnerDigest(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:16])
}

// 平台身份独立于网页用户名和手机号。冒号不属于可注册用户名字符，账户没有密码或找回方式。
func partnerUserIdentity(partnerID, externalID string) (string, error) {
	if !partnerAccountKey.MatchString(partnerID) || !partnerAccountKey.MatchString(externalID) {
		return "", BadAuthRequest("平台标识和外部用户标识须为 1 至 64 位字母、数字、下划线或连字符")
	}
	return "pt_" + partnerDigest("partner:v1:"+partnerID+":"+externalID), nil
}

func partnerUsername(partnerID, userID string) string {
	return "partner:" + partnerDigest(partnerID) + ":" + userID
}

func checkPartnerAccount(user *model.User, partnerID string, err error) (*model.User, error) {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, NotFound("平台用户不存在")
	}
	if err != nil {
		return nil, err
	}
	if user == nil || !partnerAccountID.MatchString(user.ID) || user.Role != model.UserRoleUser ||
		user.PasswordHash != "" || user.Email != "" || user.Phone != "" || user.LastLoginAt != nil ||
		!strings.HasPrefix(user.Username, "partner:") || !strings.HasSuffix(user.Username, ":"+user.ID) ||
		(partnerID != "" && user.Username != partnerUsername(partnerID, user.ID)) {
		return nil, NotFound("平台用户不存在")
	}
	if user.Status != model.UserStatusActive {
		return nil, Forbidden("平台用户已停用")
	}
	return user, nil
}

func (s *Service) EnsurePartnerUser(partnerID, externalID string) (*model.User, error) {
	userID, err := partnerUserIdentity(partnerID, externalID)
	if err != nil {
		return nil, err
	}
	// 首个注册用户由登录流程初始化为管理员，避免抢占该位置。
	admins, err := s.repo.ActiveAdminCountExcluding("")
	if err != nil {
		return nil, err
	}
	if admins == 0 {
		return nil, NewAppError(409, "请先完成平台管理员初始化")
	}
	var account *model.User
	err = s.repo.Transaction(func(tx *repository.Repository) error {
		if err := tx.InsertPartnerUser(&model.User{
			ID: userID, Username: partnerUsername(partnerID, userID),
			DisplayName: "平台用户 " + userID[3:11], Role: model.UserRoleUser, Status: model.UserStatusActive,
		}); err != nil {
			return err
		}
		user, err := tx.User(userID)
		account, err = checkPartnerAccount(user, partnerID, err)
		if err != nil {
			return err
		}
		_, err = tx.CreditAccount(userID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return account, nil
}

func (s *Service) PartnerUser(partnerID, externalID string) (*model.User, error) {
	id, err := partnerUserIdentity(partnerID, externalID)
	if err != nil {
		return nil, err
	}
	user, err := s.repo.User(id)
	return checkPartnerAccount(user, partnerID, err)
}

func (s *Service) PartnerBalance(userID string) (any, error) {
	user, err := s.repo.User(userID)
	if _, err := checkPartnerAccount(user, "", err); err != nil {
		return nil, err
	}
	account, err := s.repo.CreditAccount(userID)
	if err != nil {
		return nil, err
	}
	return map[string]int64{
		"availableMicrocredits": account.AvailableMicrocredits, "reservedMicrocredits": account.ReservedMicrocredits,
		"imageAvailableMicrocredits": account.ImageAvailableMicrocredits, "imageReservedMicrocredits": account.ImageReservedMicrocredits,
		"videoAvailableMicrocredits": account.VideoAvailableMicrocredits, "videoReservedMicrocredits": account.VideoReservedMicrocredits,
		"version": account.Version,
	}, nil
}

const partnerGrantPrefix = "partner:v1:recharge:"

func partnerGrantReference(partnerID, orderID string) (string, error) {
	if !partnerAccountKey.MatchString(partnerID) || !partnerAccountKey.MatchString(orderID) {
		return "", BadAuthRequest("平台标识和订单号须为 1 至 64 位字母、数字、下划线或连字符")
	}
	// 平台内同一订单只能为一个用户充值，故唯一键不包含用户 ID。
	return partnerGrantPrefix + partnerID + ":" + orderID, nil
}

type partnerReceipt struct {
	OrderID                    string    `json:"orderId"`
	LedgerID                   string    `json:"ledgerId"`
	Status                     string    `json:"status"`
	AmountMicrocredits         int64     `json:"amountMicrocredits"`
	AvailableAfterMicrocredits int64     `json:"availableAfterMicrocredits"`
	CreatedAt                  time.Time `json:"createdAt"`
}

func partnerGrantReceipt(orderID string, entry *model.CreditLedgerEntry) partnerReceipt {
	return partnerReceipt{
		OrderID: orderID, LedgerID: entry.ID, Status: "credited", AmountMicrocredits: entry.AmountMicrocredits,
		AvailableAfterMicrocredits: entry.AvailableAfterMicrocredits, CreatedAt: entry.CreatedAt,
	}
}

func (s *Service) PartnerRecharge(partnerID, userID, orderID string, amountMicrocredits int64) (any, error) {
	reference, err := partnerGrantReference(partnerID, orderID)
	if err != nil {
		return nil, err
	}
	if !partnerAccountID.MatchString(userID) {
		return nil, NotFound("平台用户不存在")
	}
	if amountMicrocredits <= 0 || amountMicrocredits > 1_000_000_000_000 {
		return nil, BadAuthRequest("单笔充值须为 1 至 1000000000000 微积分")
	}
	if err := s.RequireFeature(FeatureCredits); err != nil {
		return nil, err
	}
	var receipt partnerReceipt
	err = s.repo.Transaction(func(tx *repository.Repository) error {
		// 复用原钱包唯一流水和原子加分；在同一事务复核账户和订单，冲突或停用时整体回滚。
		// 先占写锁也避免 SQLite 并发充值时从读事务升级写事务失败。
		if _, _, err := tx.GrantCreditsOnce(userID, model.CreditLedgerAdminGrant, amountMicrocredits, reference, "外部平台充值 "+partnerID+" / "+orderID); err != nil {
			return err
		}
		user, err := tx.LockPartnerUser(userID)
		if _, err := checkPartnerAccount(user, partnerID, err); err != nil {
			return err
		}
		entry, err := tx.PartnerGrantByReference(reference)
		if err != nil {
			return err
		}
		if entry.UserID != userID || entry.AccountID != model.PersonalCreditAccountID(userID) || entry.AmountMicrocredits != amountMicrocredits {
			conflict := NewAppError(409, "该订单已用于其他用户或金额")
			conflict.Reason = "partner_order_conflict"
			return conflict
		}
		receipt = partnerGrantReceipt(orderID, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return receipt, nil
}

func (s *Service) PartnerRechargeStatus(partnerID, userID, orderID string) (any, error) {
	reference, err := partnerGrantReference(partnerID, orderID)
	if err != nil {
		return nil, err
	}
	user, err := s.repo.User(userID)
	if _, err := checkPartnerAccount(user, partnerID, err); err != nil {
		return nil, err
	}
	entry, err := s.repo.PartnerGrantByReference(reference)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && (entry.UserID != userID || entry.AccountID != model.PersonalCreditAccountID(userID))) {
		return nil, NotFound("充值订单不存在")
	}
	if err != nil {
		return nil, err
	}
	return partnerGrantReceipt(orderID, entry), nil
}

type partnerLedgerEntry struct {
	ID                         string                 `json:"id"`
	Type                       model.CreditLedgerType `json:"type"`
	AmountMicrocredits         int64                  `json:"amountMicrocredits"`
	AvailableDeltaMicrocredits int64                  `json:"availableDeltaMicrocredits"`
	ReservedDeltaMicrocredits  int64                  `json:"reservedDeltaMicrocredits"`
	AvailableAfterMicrocredits int64                  `json:"availableAfterMicrocredits"`
	ReservedAfterMicrocredits  int64                  `json:"reservedAfterMicrocredits"`
	BillingOrderID             string                 `json:"billingOrderId,omitempty"`
	OrderID                    string                 `json:"orderId,omitempty"`
	CreatedAt                  time.Time              `json:"createdAt"`
}

type partnerLedgerPage struct {
	Entries []partnerLedgerEntry `json:"entries"`
	Total   int64                `json:"total"`
	Limit   int                  `json:"limit"`
	Offset  int                  `json:"offset"`
}

func (s *Service) PartnerLedger(userID string, limit, offset int) (any, error) {
	if limit < 1 || limit > 100 || offset < 0 {
		return nil, BadAuthRequest("limit 须为 1 到 100，offset 须为非负整数")
	}
	user, err := s.repo.User(userID)
	if _, err := checkPartnerAccount(user, "", err); err != nil {
		return nil, err
	}
	items, total, err := s.repo.PartnerLedgerEntries(userID, limit, offset)
	if err != nil {
		return nil, err
	}
	page := partnerLedgerPage{Entries: make([]partnerLedgerEntry, 0, len(items)), Total: total, Limit: limit, Offset: offset}
	for _, entry := range items {
		row := partnerLedgerEntry{
			ID: entry.ID, Type: entry.Type, AmountMicrocredits: entry.AmountMicrocredits, BillingOrderID: entry.BillingOrderID,
			AvailableDeltaMicrocredits: entry.AvailableDeltaMicrocredits, ReservedDeltaMicrocredits: entry.ReservedDeltaMicrocredits,
			AvailableAfterMicrocredits: entry.AvailableAfterMicrocredits, ReservedAfterMicrocredits: entry.ReservedAfterMicrocredits, CreatedAt: entry.CreatedAt,
		}
		if entry.Type == model.CreditLedgerAdminGrant && entry.ReferenceKey != nil && strings.HasPrefix(*entry.ReferenceKey, partnerGrantPrefix) {
			_, row.OrderID, _ = strings.Cut(strings.TrimPrefix(*entry.ReferenceKey, partnerGrantPrefix), ":")
			row.Type = "recharge"
		}
		page.Entries = append(page.Entries, row)
	}
	return page, nil
}
