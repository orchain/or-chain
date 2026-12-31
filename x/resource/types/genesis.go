package types

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
)

// DefaultGenesis 返回默认 genesis state。
// 默认 genesis 不再预置资源和租赁样例；Worker 上架资源、用户租赁资源都必须来自真实交易。
// 这样全新 API 查询不会把 A100/H100 演示资产误当成链上已有库存。
func DefaultGenesis() *GenesisState {
	return &GenesisState{
		Params:           DefaultParams(),
		ResourceListings: []ResourceListing{},
		LeaseRecords:     []LeaseRecord{},
		NextResourceId:   1,
		NextLeaseId:      1,
		// Coin 的 Go 零值没有 denom；即使没有 Lease，也必须导出规范 0uor，
		// 后续才能与 Resource 模块 Bank 余额执行确定性的聚合守恒检查。
		EscrowLiabilityUor: sdk.NewCoin(amount.BaseDenom, sdkmath.ZeroInt()),
	}
}

// Validate 执行基础 genesis state 校验，发现任何失败都会返回错误。
// 这里做字段一致性校验；owner/operator 地址格式由 keeper.InitGenesis 再使用应用 addressCodec 校验。
func (gs GenesisState) Validate() error {
	if err := gs.Params.Validate(); err != nil {
		return err
	}

	seenResources := make(map[uint64]struct{}, len(gs.ResourceListings))
	resourcesByID := make(map[uint64]ResourceListing, len(gs.ResourceListings))
	var maxResourceID uint64
	for _, resource := range gs.ResourceListings {
		if resource.ResourceId == 0 {
			return fmt.Errorf("resource_id must be positive")
		}
		if _, ok := seenResources[resource.ResourceId]; ok {
			return fmt.Errorf("duplicated resource_id %d", resource.ResourceId)
		}
		seenResources[resource.ResourceId] = struct{}{}
		if resource.ResourceId > maxResourceID {
			maxResourceID = resource.ResourceId
		}
		if resource.Owner == "" {
			return fmt.Errorf("resource %d owner cannot be empty", resource.ResourceId)
		}
		if strings.TrimSpace(resource.PayoutAddress) == "" {
			// 每个 Resource 都必须明确指定实际收款钱包；Genesis 不能依赖 owner 的隐式回退语义。
			return fmt.Errorf("resource %d payout_address cannot be empty", resource.ResourceId)
		}
		if err := validateGenesisTextLength("resource", resource.ResourceId, "name", resource.Name, gs.Params.MaxResourceNameLength, true); err != nil {
			return err
		}
		if err := validateGenesisTextLength("resource", resource.ResourceId, "region", resource.Region, gs.Params.MaxRegionLength, true); err != nil {
			return err
		}
		if err := validateGenesisTextLength("resource", resource.ResourceId, "spec_summary", resource.SpecSummary, 0, true); err != nil {
			// spec_summary 描述资源能力，genesis 导入不能绕过 RegisterResource 写入不可展示的资源。
			return err
		}
		if err := amount.ValidatePositiveUORCoin("monthly_price_uor", resource.MonthlyPriceUor); err != nil {
			return fmt.Errorf("resource %d invalid monthly_price_uor: %w", resource.ResourceId, err)
		}
		if err := amount.ValidatePositiveUORCoin("yearly_price_uor", resource.YearlyPriceUor); err != nil {
			return fmt.Errorf("resource %d invalid yearly_price_uor: %w", resource.ResourceId, err)
		}
		if resource.YearlyPriceUor.Amount.GT(resource.MonthlyPriceUor.Amount.MulRaw(12)) {
			return fmt.Errorf("resource %d yearly_price_uor cannot exceed twelve monthly periods", resource.ResourceId)
		}
		if resource.CapacitySlots == 0 {
			return fmt.Errorf("resource %d capacity_slots must be positive", resource.ResourceId)
		}
		if !IsValidResourceStatus(resource.Status) {
			return fmt.Errorf("resource %d status is invalid", resource.ResourceId)
		}
		if resource.CreatedAt < 0 || resource.UpdatedAt < resource.CreatedAt {
			// created_at/updated_at 会被索引器作为资源生命周期事实；
			// 负时间或更新时间倒退会让增量同步和审计排序失去确定语义。
			return fmt.Errorf("resource %d timestamps are invalid", resource.ResourceId)
		}
		resourcesByID[resource.ResourceId] = resource
	}
	if gs.NextResourceId == 0 {
		return fmt.Errorf("next_resource_id must be positive")
	}
	if gs.NextResourceId == math.MaxUint64 {
		return fmt.Errorf("next_resource_id overflow")
	}
	if gs.NextResourceId <= maxResourceID {
		return fmt.Errorf("next_resource_id must be greater than existing max resource_id %d", maxResourceID)
	}

	seenLeases := make(map[uint64]struct{}, len(gs.LeaseRecords))
	occupiedByResource := make(map[uint64]uint64, len(gs.ResourceListings))
	expectedEscrowLiability := sdkmath.ZeroInt()
	var maxLeaseID uint64
	for _, lease := range gs.LeaseRecords {
		if lease.LeaseId == 0 {
			return fmt.Errorf("lease_id must be positive")
		}
		if _, ok := seenLeases[lease.LeaseId]; ok {
			return fmt.Errorf("duplicated lease_id %d", lease.LeaseId)
		}
		seenLeases[lease.LeaseId] = struct{}{}
		if lease.LeaseId > maxLeaseID {
			maxLeaseID = lease.LeaseId
		}
		if lease.ResourceId == 0 {
			return fmt.Errorf("lease %d resource_id must be positive", lease.LeaseId)
		}
		if _, ok := resourcesByID[lease.ResourceId]; !ok {
			return fmt.Errorf("lease %d references missing resource %d", lease.LeaseId, lease.ResourceId)
		}
		if lease.Lessee == "" {
			return fmt.Errorf("lease %d lessee cannot be empty", lease.LeaseId)
		}
		if !IsValidLeaseStatus(lease.Status) {
			return fmt.Errorf("lease %d status is invalid", lease.LeaseId)
		}
		if lease.CreatedAt < 0 || lease.UpdatedAt < lease.CreatedAt {
			// 租赁的状态回写时间不得早于创建时间；否则 operator 审计记录与真实流转顺序互相矛盾。
			return fmt.Errorf("lease %d timestamps are invalid", lease.LeaseId)
		}
		if lease.Payee == "" {
			return fmt.Errorf("lease %d payee cannot be empty", lease.LeaseId)
		}
		var priceResource ResourceListing
		switch lease.BillingPeriod {
		case BillingPeriodMonth:
			priceResource.MonthlyPriceUor = lease.UnitPriceUor
		case BillingPeriodYear:
			priceResource.YearlyPriceUor = lease.UnitPriceUor
		default:
			return fmt.Errorf("lease %d billing_period is invalid", lease.LeaseId)
		}
		unitPrice, totalPrice, termSeconds, err := CalculateLeasePackage(
			priceResource,
			gs.Params,
			lease.BillingPeriod,
			lease.PeriodCount,
		)
		if err != nil {
			return fmt.Errorf("lease %d package snapshot is invalid: %w", lease.LeaseId, err)
		}
		if !unitPrice.Equal(lease.UnitPriceUor) ||
			!totalPrice.Equal(lease.TotalPriceUor) ||
			termSeconds != lease.TermSeconds {
			return fmt.Errorf("lease %d package price or term snapshot is inconsistent", lease.LeaseId)
		}
		if err := ValidateLeaseFinancialState(lease); err != nil {
			return fmt.Errorf("lease %d financial state is invalid: %w", lease.LeaseId, err)
		}
		if lease.ActivationDeadline <= lease.CreatedAt {
			return fmt.Errorf("lease %d activation_deadline must be later than created_at", lease.LeaseId)
		}
		if lease.Status == LeaseStatusCreated && strings.TrimSpace(lease.Operator) != "" {
			return fmt.Errorf("lease %d operator must be empty for created status", lease.LeaseId)
		}
		if (lease.Status == LeaseStatusActive || lease.Status == LeaseStatusExpired) &&
			strings.TrimSpace(lease.Operator) == "" {
			// active/expired 必然经过执行器激活；created 阶段由用户取消的 cancelled 则允许 operator 为空。
			return fmt.Errorf("lease %d operator cannot be empty for %s status", lease.LeaseId, lease.Status)
		}
		if lease.Status == LeaseStatusCreated || lease.Status == LeaseStatusActive {
			// created/active 都占用容量；genesis 不能写入超过资源容量的租赁组合，
			// 否则节点启动后资源状态和租赁记录会天然不一致。
			occupiedByResource[lease.ResourceId]++
		}
		if lease.Status == LeaseStatusCreated {
			// 新协议只在等待激活阶段持有托管负债；激活会一次性付款，
			// 激活前取消会一次性退款，因此其他状态都不应继续占用模块托管余额。
			expectedEscrowLiability = expectedEscrowLiability.Add(lease.TotalPriceUor.Amount)
		}
	}
	for resourceID, occupied := range occupiedByResource {
		resource := resourcesByID[resourceID]
		if occupied > uint64(resource.CapacitySlots) {
			return fmt.Errorf("resource %d occupied leases exceed capacity_slots", resourceID)
		}
		if occupied >= uint64(resource.CapacitySlots) && resource.Status == ResourceStatusAvailable {
			return fmt.Errorf("resource %d is full but status is available", resourceID)
		}
	}
	for _, resource := range gs.ResourceListings {
		occupied := occupiedByResource[resource.ResourceId]
		if occupied < uint64(resource.CapacitySlots) && resource.Status == ResourceStatusLeased {
			// leased 只能表示容量已满；未满资源如果在 genesis 中被标记为 leased，
			// 节点启动后会拒绝后续租赁，但链上租赁记录又显示仍有空余容量。
			return fmt.Errorf("resource %d is not full but status is leased", resource.ResourceId)
		}
	}
	if gs.NextLeaseId == 0 {
		return fmt.Errorf("next_lease_id must be positive")
	}
	if gs.NextLeaseId == math.MaxUint64 {
		return fmt.Errorf("next_lease_id overflow")
	}
	if gs.NextLeaseId <= maxLeaseID {
		return fmt.Errorf("next_lease_id must be greater than existing max lease_id %d", maxLeaseID)
	}
	if gs.EscrowLiabilityUor.Denom != "" {
		if err := amount.ValidateNonNegativeUORCoin("escrow_liability_uor", gs.EscrowLiabilityUor); err != nil {
			return err
		}
		if !gs.EscrowLiabilityUor.Amount.Equal(expectedEscrowLiability) {
			return fmt.Errorf(
				"escrow_liability_uor %s does not equal lease outstanding sum %s",
				gs.EscrowLiabilityUor.Amount,
				expectedEscrowLiability,
			)
		}
	}

	return nil
}

func validateGenesisTextLength(entity string, id uint64, field string, value string, max uint64, required bool) error {
	if !utf8.ValidString(value) {
		// Genesis JSON 必须能够无损往返；非法 UTF-8 会被 JSON 编码器替换，导致导入值和导出值不再相同。
		return fmt.Errorf("%s %d %s must be valid UTF-8", entity, id, field)
	}
	value = strings.TrimSpace(value)
	if required && value == "" {
		return fmt.Errorf("%s %d %s cannot be empty", entity, id, field)
	}
	if max > 0 && uint64(utf8.RuneCountInString(value)) > max {
		// 资源运行时入口按 rune 数限制 name/region，genesis 也要一致，
		// 这样中文地域名不会被字节数误判，超长筛选字段也不能绕过参数上限。
		return fmt.Errorf("%s %d %s length exceeds %d", entity, id, field, max)
	}
	return nil
}
