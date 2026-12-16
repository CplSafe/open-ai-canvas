package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"time"

	"yingce/backend/internal/imagebilling"
	"yingce/backend/internal/model"
	"yingce/backend/internal/repository"
)

// Public online inference prices checked 2026-12-16.
// https://console.volcengine.com/ark/region%3Acn-beijing/docs/model-pricing
// All monetary constants below use micro-CNY; video prices are per million tokens.
const (
	arkPricingKey    = "ark_media_pricing_v1"
	arkMiniKey       = "doubao-seedance-2-0-mini-260615"
	arkTariffVersion = "2026-12-16"
)

type ArkPricingInput struct {
	Enabled       bool    `json:"enabled"`
	YuanPerCredit float64 `json:"yuanPerCredit"`
	Multiplier    float64 `json:"multiplier"`
	Revision      int64   `json:"revision"`
}

type arkPriceDisplay struct {
	Model        string `json:"model"`
	Kind         string `json:"kind"`
	Managed      bool   `json:"managed"`
	PriceSummary string `json:"priceSummary"`
}

type ArkPricingView struct {
	ArkPricingInput
	UpdatedAt *time.Time        `json:"updatedAt,omitempty"`
	Models    []arkPriceDisplay `json:"models"`
}

// Only the native single, zero-priced default SKU can be adopted. A change
// through the manual editor always takes precedence over an automatic refresh.
type arkAppliedPrice struct {
	TierID                   string
	OriginalReferenceBilling bool
	OriginalConfigured       bool
	Selling                  model.CreditCostPricing
	Cost                     model.CreditCostPricing
}

type arkPricingState struct {
	ArkPricingInput
	Tariff  string
	Managed map[string]arkAppliedPrice
	Manual  map[string]bool
}

func (p ArkPricingInput) validate() error {
	valid := func(v, min, max, scale float64) bool {
		return v >= min && v <= max && math.Round(v*scale)/scale == v
	}
	if !valid(p.YuanPerCredit, 0.0001, 100, 1e6) || !valid(p.Multiplier, 0.01, 100, 1e4) || p.Revision < 0 {
		return BadAuthRequest("积分单价须为 0.0001 至 100 元，最多六位小数；售价倍率须为 0.01 至 100，最多四位小数")
	}
	if p.convert(23_000_000, true) > maxChannelModelTokenPriceMicrocredits {
		return BadAuthRequest("换算后视频每百万 Token 超过 100 万积分，请提高积分单价或降低倍率")
	}
	return nil
}

// Convert just once, rounding up to a microcredit. Even the highest configured
// price (23e6) * 100 * maximum BPS (1e6) fits int64.
func (p ArkPricingInput) convert(microYuan int64, selling bool) int64 {
	rate := int64(math.Round(p.YuanPerCredit * 1e6))
	bps := int64(10_000)
	if selling {
		bps = int64(math.Round(p.Multiplier * 1e4))
	}
	return (microYuan*100*bps + rate - 1) / rate
}

func (p ArkPricingInput) prices(kind string, selling bool) model.CreditCostPricing {
	price := func(n int64) int64 { return p.convert(n, selling) }
	if kind == "image" {
		return model.CreditCostPricing{Configured: true, ImagePricing: &model.ImagePricing{
			InputPriceMicrocredits: price(50_000),
			OutputTiers: []model.ImagePriceTier{
				{MaxPixels: 2_610_000, UnitPriceMicrocredits: price(130_000)},
				{MaxPixels: 4_630_000, UnitPriceMicrocredits: price(230_000)},
				{MaxPixels: 8_300_000, UnitPriceMicrocredits: price(520_000)},
			},
		}}
	}
	return model.CreditCostPricing{Configured: true, OutputTokenPriceMicrocredits: price(23_000_000), ReferenceVideoOutputTokenPriceMicrocredits: price(14_000_000)}
}

func readArkPrices(row *model.SystemSetting) (arkPricingState, error) {
	state := arkPricingState{ArkPricingInput: ArkPricingInput{YuanPerCredit: 0.01, Multiplier: 1}, Managed: map[string]arkAppliedPrice{}, Manual: map[string]bool{}}
	if row != nil {
		if err := json.Unmarshal([]byte(row.ValueJSON), &state); err != nil || state.Managed == nil || state.Manual == nil || state.validate() != nil {
			return state, errors.New("火山计费配置读取失败")
		}
	}
	return state, nil
}

func arkModels(repo *repository.Repository, lock bool) ([]model.ChannelModel, error) {
	return repo.SystemModelsForPricing([]string{seedream55Model, arkMiniKey}, lock)
}

func arkEligible(m model.ChannelModel) bool {
	if (m.ModelKey != seedream55Model || m.Capability != "image" || !model.IsVolcengineArkImageProtocol(m.Protocol)) &&
		(m.ModelKey != arkMiniKey || m.Capability != "video" || !model.IsVolcengineArkVideoProtocol(m.Protocol)) {
		return false
	}
	if len(m.PriceTiers) != 1 || m.PriceCurrency != model.PriceCurrencyCredits || (m.ProviderModelKey != "" && m.ProviderModelKey != m.ModelKey) {
		return false
	}
	t := m.PriceTiers[0]
	return t.Enabled && t.SelectorKey == "{}" && (t.ProviderModelKey == "" || t.ProviderModelKey == m.ModelKey) &&
		!t.TokenPriceRulesEnabled && len(t.TokenPriceRules) == 0 && t.InputTokenPriceMicrocredits == 0 &&
		t.CachedTokenPriceMicrocredits == 0 && t.CacheWriteTokenPriceMicrocredits == 0 && t.UnitPriceMicrocredits == 0 && t.ReferenceVideoUnitPriceMicrocredits == 0
}

func arkCurrentSelling(t model.ChannelModelPriceTier) model.CreditCostPricing {
	return model.CreditCostPricing{Configured: t.PriceConfigured, ImagePricing: t.ImagePricing, OutputTokenPriceMicrocredits: t.OutputTokenPriceMicrocredits, ReferenceVideoOutputTokenPriceMicrocredits: t.ReferenceVideoOutputTokenPriceMicrocredits}
}

func (old arkAppliedPrice) matches(m model.ChannelModel) bool {
	if !arkEligible(m) {
		return false
	}
	t := m.PriceTiers[0]
	return old.TierID == t.ID && t.BillingMode == arkBillingMode(m.Capability) && m.BillingMode == t.BillingMode &&
		m.ReferenceVideoBilling == (m.Capability == "video") && reflect.DeepEqual(arkCurrentSelling(t), old.Selling) && reflect.DeepEqual(t.CostPricing, old.Cost)
}

func arkBillingMode(kind string) string {
	if kind == "image" {
		return imagebilling.Mode
	}
	return "token"
}

func arkView(state arkPricingState, row *model.SystemSetting, items []model.ChannelModel) ArkPricingView {
	view := ArkPricingView{ArkPricingInput: state.ArkPricingInput, Models: []arkPriceDisplay{}}
	if row != nil && state.Revision > 0 {
		view.UpdatedAt = &row.UpdatedAt
	}
	for _, m := range items {
		price, managed := state.Managed[m.ID]
		managed = managed && price.matches(m)
		summary := "参考图 0.05 元/张，输出按像素分档 0.13 / 0.23 / 0.52 元/张"
		if m.Capability == "video" {
			summary = "每百万 Token 23 元，含参考视频 14 元（480p / 720p）"
		}
		if managed {
			credits := func(n int64) string { return fmt.Sprintf("%g", float64(n)/float64(CreditScale)) }
			if m.Capability == "video" {
				summary += fmt.Sprintf(" · 售价 %s / %s 积分", credits(price.Selling.OutputTokenPriceMicrocredits), credits(price.Selling.ReferenceVideoOutputTokenPriceMicrocredits))
			} else {
				img := price.Selling.ImagePricing
				summary += " · 参考图 " + credits(img.InputPriceMicrocredits) + " 积分，输出"
				for _, tier := range img.OutputTiers {
					summary += " " + credits(tier.UnitPriceMicrocredits)
				}
				summary += " 积分"
			}
		}
		view.Models = append(view.Models, arkPriceDisplay{Model: m.ModelKey, Kind: m.Capability, Managed: managed, PriceSummary: summary})
	}
	return view
}

func (s *Service) AdminArkPricing(actor *model.User) (ArkPricingView, error) {
	if err := s.RequireAdmin(actor); err != nil {
		return ArkPricingView{}, err
	}
	row, err := s.repo.SystemSettingOptional(arkPricingKey)
	if err != nil {
		return ArkPricingView{}, err
	}
	state, err := readArkPrices(row)
	if err != nil {
		return ArkPricingView{}, err
	}
	items, err := arkModels(s.repo, false)
	if err != nil {
		return ArkPricingView{}, err
	}
	return arkView(state, row, items), nil
}

func (s *Service) UpdateArkPricing(actor *model.User, input ArkPricingInput) (ArkPricingView, error) {
	if err := s.RequireAdmin(actor); err != nil {
		return ArkPricingView{}, err
	}
	return s.saveArkPrices(actor, input)
}

// InitializeArkPricing is only invoked by the explicit server-side init command.
// Revision zero prevents a later deployment from resetting the operator's settings.
func (s *Service) InitializeArkPricing() (ArkPricingView, error) {
	return s.saveArkPrices(&model.User{ID: "system"}, ArkPricingInput{Enabled: true, YuanPerCredit: 0.01, Multiplier: 1})
}

func (s *Service) saveArkPrices(actor *model.User, input ArkPricingInput) (ArkPricingView, error) {
	var view ArkPricingView
	if err := input.validate(); err != nil {
		return view, err
	}
	err := s.repo.Transaction(func(tx *repository.Repository) error {
		row, err := tx.LockPricingSetting(arkPricingKey)
		if err != nil {
			return err
		}
		state, err := readArkPrices(row)
		if err != nil {
			return err
		}
		if input.Revision != state.Revision {
			return NewAppError(409, "配置已更新，请重新打开火山计费设置")
		}
		items, err := arkModels(tx, true)
		if err != nil {
			return err
		}
		before := state.ArkPricingInput
		for i := range items {
			if err := s.applyArkPrices(tx, &state, input, &items[i]); err != nil {
				return err
			}
		}
		input.Revision++
		state.ArkPricingInput = input
		state.Tariff = arkTariffVersion
		encoded, err := json.Marshal(state)
		if err != nil {
			return err
		}
		row.ValueJSON = string(encoded)
		row.UpdatedBy = actor.ID
		if err := tx.SaveSystemSetting(row); err != nil {
			return err
		}
		view = arkView(state, row, items)
		event, err := newAdminAuditEvent(actor, "ark_pricing.update", "system_setting", arkPricingKey, "更新火山图片与视频计费", map[string]any{"before": before, "after": view, "tariff": state.Tariff})
		if err != nil {
			return err
		}
		return tx.AppendAdminAudit(event)
	})
	if err == nil {
		s.invalidateRouteCatalog()
	}
	return view, err
}

func (s *Service) applyArkPrices(tx *repository.Repository, state *arkPricingState, input ArkPricingInput, m *model.ChannelModel) error {
	old, managed := state.Managed[m.ID]
	if managed && !old.matches(*m) {
		delete(state.Managed, m.ID)
		state.Manual[m.ID] = true
		return nil
	}
	if !arkEligible(*m) || state.Manual[m.ID] {
		return nil
	}
	t := &m.PriceTiers[0]
	if !managed {
		if !input.Enabled || t.BillingMode != "fixed_request" || m.BillingMode != "fixed_request" ||
			t.ImagePricing != nil || t.OutputTokenPriceMicrocredits != 0 || t.ReferenceVideoOutputTokenPriceMicrocredits != 0 || t.CostPricing != (model.CreditCostPricing{}) {
			return nil
		}
		old = arkAppliedPrice{TierID: t.ID, OriginalReferenceBilling: m.ReferenceVideoBilling, OriginalConfigured: t.PriceConfigured}
	}
	if input.Enabled {
		old.Selling = input.prices(m.Capability, true)
		old.Cost = input.prices(m.Capability, false)
		state.Managed[m.ID] = old
		if managed && old.matches(*m) {
			return nil
		}
		m.ReferenceVideoBilling = m.Capability == "video"
		t.BillingMode = arkBillingMode(m.Capability)
		t.PriceConfigured = true
		t.ImagePricing = old.Selling.ImagePricing
		t.CostPricing = old.Cost
		t.OutputTokenPriceMicrocredits = old.Selling.OutputTokenPriceMicrocredits
		t.ReferenceVideoOutputTokenPriceMicrocredits = old.Selling.ReferenceVideoOutputTokenPriceMicrocredits
	} else {
		m.ReferenceVideoBilling = old.OriginalReferenceBilling
		t.BillingMode = "fixed_request"
		t.PriceConfigured = old.OriginalConfigured
		t.ImagePricing = nil
		t.CostPricing = model.CreditCostPricing{}
		t.OutputTokenPriceMicrocredits = 0
		t.ReferenceVideoOutputTokenPriceMicrocredits = 0
		delete(state.Managed, m.ID)
	}
	if err := validateChannelModelTierPricing(m.Capability, m.Protocol, t.BillingMode, ChannelModelPriceTierRequest{
		ImagePricing: t.ImagePricing, CostPricing: t.CostPricing, OutputTokenPriceMicrocredits: t.OutputTokenPriceMicrocredits,
		ReferenceVideoOutputTokenPriceMicrocredits: t.ReferenceVideoOutputTokenPriceMicrocredits,
	}); err != nil {
		return err
	}
	s.applyChannelModelPriceTierSummary(m, m.PriceTiers)
	m.PriceVersion++
	return tx.SaveChannelModelWithPriceTiers(m, m.PriceTiers)
}
