package repository

import (
	"gorm.io/gorm/clause"
	"yingce/backend/internal/model"
)

// 只在首次接入时创建，重放开户请求不能修改既有身份、状态或余额。
func (r *Repository) InsertPartnerUser(user *model.User) error {
	return r.db.Clauses(clause.OnConflict{DoNothing: true}).Create(user).Error
}

func (r *Repository) LockPartnerUser(userID string) (*model.User, error) {
	var user model.User
	err := r.db.Clauses(clause.Locking{Strength: "UPDATE"}).First(&user, "id = ?", userID).Error
	return &user, err
}

func (r *Repository) PartnerGrantByReference(reference string) (*model.CreditLedgerEntry, error) {
	var entry model.CreditLedgerEntry
	err := r.db.First(&entry, "reference_key = ? AND type = ?", reference, model.CreditLedgerAdminGrant).Error
	return &entry, err
}

// 平台对账需要冻结行和结算行，个人消费列表会合并或过滤这些行。
func (r *Repository) PartnerLedgerEntries(userID string, limit, offset int) ([]model.CreditLedgerEntry, int64, error) {
	var items []model.CreditLedgerEntry
	var total int64
	q := r.db.Model(&model.CreditLedgerEntry{}).Where("account_id = ? AND user_id = ?", model.PersonalCreditAccountID(userID), userID)
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	err := q.Order("created_at DESC, id DESC").Limit(limit).Offset(offset).Find(&items).Error
	return items, total, err
}
