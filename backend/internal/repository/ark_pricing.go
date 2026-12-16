package repository

import (
	"gorm.io/gorm/clause"
	"yingce/backend/internal/model"
)

// LockPricingSetting also serializes the very first write (when no row exists yet).
// Always call inside a transaction, before taking any channel locks.
func (r *Repository) LockPricingSetting(key string) (*model.SystemSetting, error) {
	row := model.SystemSetting{Key: key, ValueJSON: "{}"}
	if err := r.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return nil, err
	}
	var current model.SystemSetting
	err := r.db.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, "key = ?", key).Error
	return &current, err
}

// Only system channels are eligible. Re-read prices under the same channel
// locks used by the normal model editor, in stable order across channels.
func (r *Repository) SystemModelsForPricing(keys []string, lock bool) ([]model.ChannelModel, error) {
	channels := r.db.Model(&model.ModelChannel{}).Select("id").Where("scope = ?", model.ChannelScopeSystem)
	var ids []string
	if err := r.db.Model(&model.ChannelModel{}).Distinct("channel_id").Where("channel_id IN (?) AND model_key IN ?", channels, keys).Pluck("channel_id", &ids).Error; err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if lock {
		if err := r.LockSystemChannelConfiguration(ids); err != nil {
			return nil, err
		}
	}
	var items []model.ChannelModel
	if err := r.db.Where("channel_id IN ? AND model_key IN ?", ids, keys).Order("model_key, id").Find(&items).Error; err != nil {
		return nil, err
	}
	refs := make([]*model.ChannelModel, len(items))
	for i := range items {
		refs[i] = &items[i]
	}
	return items, r.attachChannelModelPriceTiers(refs)
}
