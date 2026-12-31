package keeper

import (
	"math"
	"strings"
	"unicode/utf8"

	"cosmossdk.io/core/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	"orchain/internal/amount"
	"orchain/internal/platform"
	"orchain/x/resource/types"
)

// canonicalAddress 校验用户输入地址，并返回应用 codec 生成的唯一 Bech32 文本。
// 全大写和全小写 Bech32 可以表示同一组账户 bytes；权限比较、事件和新状态不能依赖调用方原始大小写。
func canonicalAddress(addressCodec address.Codec, label string, value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", types.ErrInvalidRequest.Wrapf("%s cannot be empty", label)
	}
	addressBytes, err := addressCodec.StringToBytes(value)
	if err != nil {
		return "", types.ErrInvalidRequest.Wrapf("invalid %s: %v", label, err)
	}
	if len(addressBytes) != common.AddressLength {
		// Cosmos Bech32 codec 接受可变长度字节，但资源 actor 会进入固定 20 字节 EVM address 参数和事件；
		// 若不在状态写入前拒绝，21 字节会被截断、19 字节会被补零，链上身份将发生碰撞或漂移。
		return "", types.ErrInvalidRequest.Wrapf("invalid %s: address must decode to %d bytes", label, common.AddressLength)
	}
	if common.BytesToAddress(addressBytes) == (common.Address{}) {
		// 全零账户虽然长度和 Bech32 校验都合法，却没有可用签名者；
		// owner/lessee/operator 一旦使用它，资源权限、租金或租约状态就会永久锁死。
		return "", types.ErrInvalidRequest.Wrapf("invalid %s: zero address is not allowed", label)
	}
	canonical, err := addressCodec.BytesToString(addressBytes)
	if err != nil || canonical == "" {
		return "", types.ErrInvalidRequest.Wrapf("invalid %s: cannot encode canonical address", label)
	}
	return canonical, nil
}

// canonicalPayoutAddress 校验并规范化会实际接收激活款的 Resource 收款钱包。
// 普通地址校验只保证可映射到 EVM 账户；这里额外排除预编译和模块账户，避免不可撤销租金进入无私钥目标。
func canonicalPayoutAddress(addressCodec address.Codec, value string) (string, error) {
	canonical, err := canonicalAddress(addressCodec, "payout_address", value)
	if err != nil {
		return "", err
	}
	addressBytes, err := addressCodec.StringToBytes(canonical)
	if err != nil {
		return "", types.ErrInvalidRequest.Wrapf("invalid payout_address: %v", err)
	}
	if platform.IsProtectedPayoutAddress(addressBytes) {
		return "", types.ErrInvalidRequest.Wrap(
			"payout_address cannot be a protected or non-signable destination",
		)
	}
	return canonical, nil
}

// decodeStoredAddress 校验已落库地址并返回底层账户 bytes，错误统一归类为共识状态损坏。
func decodeStoredAddress(addressCodec address.Codec, label string, value string) ([]byte, error) {
	if strings.TrimSpace(value) == "" {
		return nil, types.ErrInternal.Wrapf("invalid stored %s: cannot be empty", label)
	}
	addressBytes, err := addressCodec.StringToBytes(value)
	if err != nil {
		return nil, types.ErrInternal.Wrapf("invalid stored %s: %v", label, err)
	}
	if len(addressBytes) != common.AddressLength {
		// 存量地址也会进入 EVM ABI；仅能被 Bech32 解码、但不是 20 字节仍属于不可继续消费的坏状态。
		return nil, types.ErrInternal.Wrapf("invalid stored %s: address must decode to %d bytes", label, common.AddressLength)
	}
	if common.BytesToAddress(addressBytes) == (common.Address{}) {
		// 存量零地址代表历史状态绕过了当前 actor 约束；读侧必须按链状态损坏暴露，
		// 不能继续把租金付给不可控账户或把零地址当成合法权限主体。
		return nil, types.ErrInternal.Wrapf("invalid stored %s: zero address is not allowed", label)
	}
	return addressBytes, nil
}

// canonicalStoredAddress 把合法存量地址转换为 codec canonical 文本，供更新和 Genesis 导出逐步修复旧大小写表示。
func canonicalStoredAddress(addressCodec address.Codec, label string, value string) (string, error) {
	addressBytes, err := decodeStoredAddress(addressCodec, label, value)
	if err != nil {
		return "", err
	}
	canonical, err := addressCodec.BytesToString(addressBytes)
	if err != nil || canonical == "" {
		return "", types.ErrInternal.Wrapf("invalid stored %s: cannot encode canonical address", label)
	}
	return canonical, nil
}

// decodeStoredPayoutAddress 校验已落库 Resource 收款地址仍是可签名的普通账户。
// 旧 Genesis 或直接 KV 写入可能绕过当前消息校验；查询和创建 Lease 前必须按内部状态损坏阻断这类地址。
func decodeStoredPayoutAddress(addressCodec address.Codec, value string) ([]byte, error) {
	addressBytes, err := decodeStoredAddress(addressCodec, "resource payout_address", value)
	if err != nil {
		return nil, err
	}
	if platform.IsProtectedPayoutAddress(addressBytes) {
		return nil, types.ErrInternal.Wrap(
			"invalid stored resource payout_address: protected or non-signable destination",
		)
	}
	return addressBytes, nil
}

func validateTextLength(label string, value string, max uint64, required bool) error {
	if !utf8.ValidString(value) {
		// protobuf 二进制 string 不应被假定为合法 UTF-8；非法字节进入状态后会在 JSON Gateway 中被替换，无法无损查询和导出。
		return types.ErrInvalidRequest.Wrapf("%s must be valid UTF-8", label)
	}
	value = strings.TrimSpace(value)
	if required && value == "" {
		return types.ErrInvalidRequest.Wrapf("%s cannot be empty", label)
	}
	if max > 0 && uint64(utf8.RuneCountInString(value)) > max {
		return types.ErrInvalidRequest.Wrapf("%s length exceeds %d", label, max)
	}
	return nil
}

func validateStoredTextLength(label string, value string, max uint64, required bool) error {
	if !utf8.ValidString(value) {
		// 该值已经来自共识状态，非法 UTF-8 说明旧迁移或直接写库绕过了 Msg 校验，应按内部状态损坏处理。
		return types.ErrInternal.Wrapf("invalid stored %s: must be valid UTF-8", label)
	}
	value = strings.TrimSpace(value)
	if required && value == "" {
		// 该文本来自已保存的链上资源/租赁状态，不是本次查询参数；为空说明状态绕过了 Msg 校验。
		return types.ErrInternal.Wrapf("invalid stored %s: cannot be empty", label)
	}
	if max > 0 && uint64(utf8.RuneCountInString(value)) > max {
		// 查询层输出前也要防御旧 genesis/迁移写入的超长文本，避免前端拿到运行时永远写不出的状态。
		return types.ErrInternal.Wrapf("invalid stored %s: length exceeds %d", label, max)
	}
	return nil
}

// normalizeResourceText 把资源展示字段收敛为 MsgRegister/MsgUpdate 已采用的首尾空白规范。
// 该函数返回副本，不修改调用者或底层状态；用于兼容旧 Genesis 后再向查询、导出提供唯一文本表示。
func normalizeResourceText(resource types.ResourceListing) types.ResourceListing {
	resource.Name = strings.TrimSpace(resource.Name)
	resource.Region = strings.TrimSpace(resource.Region)
	resource.SpecSummary = strings.TrimSpace(resource.SpecSummary)
	return resource
}

func validateResourceFields(
	params types.Params,
	name string,
	region string,
	specSummary string,
	monthlyPriceUOR sdk.Coin,
	yearlyPriceUOR sdk.Coin,
	capacitySlots uint32,
) error {
	if err := validateTextLength("name", name, params.MaxResourceNameLength, true); err != nil {
		return err
	}
	if err := validateTextLength("region", region, params.MaxRegionLength, true); err != nil {
		return err
	}
	if err := validateTextLength("spec_summary", specSummary, 0, true); err != nil {
		// spec_summary 是资源能力摘要，写入时必须明确 GPU/规格信息，前端才能可靠展示和筛选资源。
		return err
	}
	if err := validateResourcePrices(monthlyPriceUOR, yearlyPriceUOR); err != nil {
		return err
	}
	if capacitySlots == 0 {
		return types.ErrInvalidRequest.Wrap("capacity_slots must be positive")
	}
	return nil
}

// validateResourcePrices 校验 Resource 新版包月/包年权威价格。
// 年价允许等于 12 个月总价，但不能更高；这既允许无折扣，也避免年租反而比逐月购买更贵。
func validateResourcePrices(monthly sdk.Coin, yearly sdk.Coin) error {
	if err := amount.ValidatePositiveUORCoin("monthly_price_uor", monthly); err != nil {
		return types.ErrInvalidAmount.Wrap(err.Error())
	}
	if err := amount.ValidatePositiveUORCoin("yearly_price_uor", yearly); err != nil {
		return types.ErrInvalidAmount.Wrap(err.Error())
	}
	maxYearly := monthly.Amount.MulRaw(12)
	if yearly.Amount.GT(maxYearly) {
		return types.ErrInvalidAmount.Wrapf(
			"yearly_price_uor amount %s cannot exceed twelve monthly periods %s",
			yearly.Amount,
			maxYearly,
		)
	}
	return nil
}

func validateStoredResourceForRead(addressCodec address.Codec, params types.Params, resource types.ResourceListing) error {
	if _, err := decodeStoredResourceOwner(addressCodec, resource.Owner); err != nil {
		return err
	}
	if _, err := decodeStoredPayoutAddress(addressCodec, resource.PayoutAddress); err != nil {
		return err
	}
	if err := validateStoredTextLength("resource name", resource.Name, params.MaxResourceNameLength, true); err != nil {
		return err
	}
	if err := validateStoredTextLength("resource region", resource.Region, params.MaxRegionLength, true); err != nil {
		return err
	}
	if err := validateStoredTextLength("resource spec_summary", resource.SpecSummary, 0, true); err != nil {
		// spec_summary 来自已保存资源；为空表示旧 genesis/迁移绕过了挂牌入口，查询层不能输出坏目录项。
		return err
	}
	if err := validateResourcePrices(resource.MonthlyPriceUor, resource.YearlyPriceUor); err != nil {
		return types.ErrInternal.Wrapf("invalid stored resource prices: %v", err)
	}
	if err := validateStoredTimestamps("resource", resource.ResourceId, resource.CreatedAt, resource.UpdatedAt); err != nil {
		return err
	}
	return validateStoredResourceForLease(resource)
}

func validateResourceStatus(status string) error {
	if !types.IsValidResourceStatus(status) {
		return types.ErrInvalidRequest.Wrap("status is invalid")
	}
	return nil
}

func validateStoredResourceForLease(resource types.ResourceListing) error {
	if !types.IsValidResourceStatus(resource.Status) {
		// resource.status 来自链上存储，不是 CreateLease 本次入参；
		// 非法枚举说明 genesis/迁移/存储损坏，应按内部错误处理，而不是让租赁用户修改参数。
		return types.ErrInternal.Wrapf("invalid stored resource status: %s", resource.Status)
	}
	if resource.CapacitySlots == 0 {
		// Register/Update/Genesis 都要求 capacity_slots 为正；
		// 租赁入口再次防御旧状态，避免把损坏容量伪装成普通“资源已满”。
		return types.ErrInternal.Wrap("invalid stored resource capacity_slots: must be positive")
	}
	return nil
}

func decodeStoredResourceOwner(addressCodec address.Codec, owner string) ([]byte, error) {
	// resource.owner 是更新权限、租赁收款和 EVM 事件的链上锚点，使用通用存量地址不变量保持错误分类一致。
	return decodeStoredAddress(addressCodec, "resource owner", owner)
}

// validateStoredLeaseFinancialSnapshot 校验查询和生命周期处理依赖的 v5 Lease 完整快照。
// v5 是全新 Genesis，任何缺少套餐、付款结果或收款人快照的旧记录都按内部状态损坏拒绝。
func validateStoredLeaseFinancialSnapshot(
	addressCodec address.Codec,
	params types.Params,
	lease types.LeaseRecord,
) error {
	if lease.ResourceId == 0 {
		// LeaseRecord.resource_id 是租约与容量账本的外键，0 不可能由正常 CreateLease 产生。
		return types.ErrInternal.Wrap("invalid stored lease resource_id: must be positive")
	}
	if _, err := decodeStoredAddress(addressCodec, "lease lessee", lease.Lessee); err != nil {
		return err
	}
	if !types.IsValidLeaseStatus(lease.Status) {
		return types.ErrInternal.Wrapf("invalid stored lease status: %s", lease.Status)
	}
	if err := validateStoredTimestamps("lease", lease.LeaseId, lease.CreatedAt, lease.UpdatedAt); err != nil {
		return err
	}
	if lease.Status == types.LeaseStatusCreated && strings.TrimSpace(lease.Operator) != "" {
		return types.ErrInternal.Wrap("invalid stored lease operator: must be empty for created status")
	}
	if (lease.Status == types.LeaseStatusActive || lease.Status == types.LeaseStatusExpired) &&
		strings.TrimSpace(lease.Operator) == "" {
		// active/expired 必须经过执行器激活；用户在开通前自行取消时，cancelled 可以没有 operator。
		return types.ErrInternal.Wrapf("invalid stored lease operator: cannot be empty for %s status", lease.Status)
	}
	if strings.TrimSpace(lease.Operator) != "" {
		if _, err := decodeStoredAddress(addressCodec, "lease operator", lease.Operator); err != nil {
			return err
		}
	}
	if _, err := decodeStoredPayoutAddress(addressCodec, lease.Payee); err != nil {
		return err
	}

	var priceResource types.ResourceListing
	switch lease.BillingPeriod {
	case types.BillingPeriodMonth:
		priceResource.MonthlyPriceUor = lease.UnitPriceUor
	case types.BillingPeriodYear:
		priceResource.YearlyPriceUor = lease.UnitPriceUor
	default:
		return types.ErrInternal.Wrapf("invalid stored lease billing_period: %s", lease.BillingPeriod)
	}
	unitPrice, totalPrice, termSeconds, err := types.CalculateLeasePackage(
		priceResource,
		params,
		lease.BillingPeriod,
		lease.PeriodCount,
	)
	if err != nil {
		return types.ErrInternal.Wrapf("invalid stored lease package snapshot: %v", err)
	}
	if !unitPrice.Equal(lease.UnitPriceUor) ||
		!totalPrice.Equal(lease.TotalPriceUor) ||
		termSeconds != lease.TermSeconds {
		return types.ErrInternal.Wrap("invalid stored lease package price or term snapshot")
	}
	if lease.ActivationDeadline <= lease.CreatedAt {
		return types.ErrInternal.Wrap("invalid stored lease activation_deadline: must be later than created_at")
	}
	if err := types.ValidateLeaseFinancialState(lease); err != nil {
		return types.ErrInternal.Wrapf("invalid stored lease financial state: %v", err)
	}
	return nil
}

// validateStoredTimestamps 校验已经进入共识状态的创建/更新时间轴，失败统一归类为内部状态损坏。
func validateStoredTimestamps(entity string, id uint64, createdAt int64, updatedAt int64) error {
	if createdAt < 0 || updatedAt < createdAt {
		// updated_at 可与 created_at 相等，但不能倒退；负 Unix 秒也不属于本模块允许的业务时间域。
		return types.ErrInternal.Wrapf("invalid stored %s %d timestamps: created_at must be non-negative and updated_at must not precede it", entity, id)
	}
	return nil
}

func validateOperator(addressCodec address.Codec, params types.Params, operator string) (string, error) {
	canonicalOperator, err := canonicalAddress(addressCodec, "operator", operator)
	if err != nil {
		return "", err
	}
	canonicalDefault, err := canonicalStoredAddress(addressCodec, "default_resource_operator", params.DefaultResourceOperator)
	if err != nil {
		return "", err
	}
	if canonicalOperator != canonicalDefault {
		return "", types.ErrUnauthorized.Wrap("operator must equal default_resource_operator")
	}
	return canonicalOperator, nil
}

func validateUniqueResourceID(seen map[uint64]struct{}, id uint64) error {
	if id == 0 {
		return types.ErrInvalidRequest.Wrap("resource_id must be positive")
	}
	if _, ok := seen[id]; ok {
		return types.ErrInvalidRequest.Wrapf("duplicated resource_id %d", id)
	}
	seen[id] = struct{}{}
	return nil
}

func validateUniqueLeaseID(seen map[uint64]struct{}, id uint64) error {
	if id == 0 {
		return types.ErrInvalidRequest.Wrap("lease_id must be positive")
	}
	if _, ok := seen[id]; ok {
		return types.ErrInvalidRequest.Wrapf("duplicated lease_id %d", id)
	}
	seen[id] = struct{}{}
	return nil
}

func validateNextID(label string, nextID uint64, maxID uint64) error {
	if nextID == 0 {
		return types.ErrInvalidRequest.Wrapf("%s must be positive", label)
	}
	if nextID == math.MaxUint64 {
		return types.ErrOverflow.Wrapf("%s overflow", label)
	}
	if nextID <= maxID {
		return types.ErrInvalidRequest.Wrapf("%s must be greater than existing max id %d", label, maxID)
	}
	return nil
}
