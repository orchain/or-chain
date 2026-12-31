package keeper

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"cosmossdk.io/core/address"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"orchain/internal/amount"
	"orchain/x/registry/types"
)

// evmAddressLength 固定 Registry owner/creator 可映射的 EVM 账户字节数。
const evmAddressLength = 20

// isZeroRegistryAddressBytes 判断非空地址是否全部为零；调用方仍需独立校验业务要求的精确长度。
// Bech32 只保证编码完整性，不保证账户可由私钥控制，因此零地址必须作为单独的不变量处理。
func isZeroRegistryAddressBytes(addressBytes []byte) bool {
	if len(addressBytes) == 0 {
		return false
	}
	for _, value := range addressBytes {
		if value != 0 {
			return false
		}
	}
	return true
}

// canonicalAddress 使用应用 addressCodec 校验并返回唯一的 bech32 文本形式。
// Bech32 允许整串大写和整串小写表示同一组账户 bytes；链上权限与 owner 索引不能直接依赖调用方原始大小写。
func canonicalAddress(addressCodec address.Codec, label string, value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", types.ErrInvalidRequest.Wrapf("%s cannot be empty", label)
	}
	addressBytes, err := addressCodec.StringToBytes(value)
	if err != nil {
		return "", types.ErrInvalidRequest.Wrapf("invalid %s: %v", label, err)
	}
	if len(addressBytes) != evmAddressLength {
		// Cosmos Bech32 codec 允许变长地址，但 Registry owner/creator 会与 EVM address 双向转换，只能是 20 bytes。
		return "", types.ErrInvalidRequest.Wrapf("invalid %s: address must be exactly %d bytes", label, evmAddressLength)
	}
	if isZeroRegistryAddressBytes(addressBytes) {
		// 零地址虽有合法长度与校验和，却不存在可签名账户；owner/creator 使用它会永久锁死更新与收款权限。
		return "", types.ErrInvalidRequest.Wrapf("invalid %s: address must not be zero", label)
	}
	canonical, err := addressCodec.BytesToString(addressBytes)
	if err != nil || canonical == "" {
		return "", types.ErrInvalidRequest.Wrapf("invalid %s: cannot encode canonical address", label)
	}
	return canonical, nil
}

// validateAddress 只暴露校验结果；需要写入状态或比较权限的调用方应使用 canonicalAddress 的返回值。
func validateAddress(addressCodec address.Codec, label string, value string) error {
	_, err := canonicalAddress(addressCodec, label, value)
	return err
}

// canonicalStoredAddress 对已落库地址执行同样的规范化，但把失败归类为内部状态损坏而不是用户参数错误。
func canonicalStoredAddress(addressCodec address.Codec, label string, value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		// 存量 owner 是权限判断依据，空值说明状态库已经损坏，不能伪装成调用者参数错误。
		return "", types.ErrInternal.Wrapf("invalid stored %s: cannot be empty", label)
	}
	addressBytes, err := addressCodec.StringToBytes(value)
	if err != nil {
		// 该地址来自已保存的 Agent/Workflow，而不是本次 Msg；
		// 解码失败必须映射为内部状态错误，避免 EVM precompile 返回 ORIGIN_UNAUTHORIZED。
		return "", types.ErrInternal.Wrapf("invalid stored %s: %v", label, err)
	}
	if len(addressBytes) != evmAddressLength {
		// 存量变长 owner 无法无损映射为 EVM 收款地址，必须按链状态损坏拒绝读取。
		return "", types.ErrInternal.Wrapf("invalid stored %s: address must be exactly %d bytes", label, evmAddressLength)
	}
	if isZeroRegistryAddressBytes(addressBytes) {
		// 存量零 owner 说明历史状态绕过了正常写入口；查询、权限比较和 Genesis 导出都必须按内部损坏停止。
		return "", types.ErrInternal.Wrapf("invalid stored %s: address must not be zero", label)
	}
	canonical, err := addressCodec.BytesToString(addressBytes)
	if err != nil || canonical == "" {
		return "", types.ErrInternal.Wrapf("invalid stored %s: cannot encode canonical address", label)
	}
	return canonical, nil
}

// validateStoredAddress 为只需校验、不需要 canonical 返回值的存量读路径提供简化入口。
func validateStoredAddress(addressCodec address.Codec, label string, value string) error {
	_, err := canonicalStoredAddress(addressCodec, label, value)
	return err
}

// storedAddressEquals 按 codec 解码后的 canonical 地址比较权限，兼容旧 genesis/旧状态中的合法大写 Bech32。
func storedAddressEquals(addressCodec address.Codec, label string, stored string, candidate string) (bool, error) {
	storedCanonical, err := canonicalStoredAddress(addressCodec, label, stored)
	if err != nil {
		return false, err
	}
	candidateCanonical, err := canonicalAddress(addressCodec, "creator", candidate)
	if err != nil {
		return false, err
	}
	return storedCanonical == candidateCanonical, nil
}

func validateStoredAgentForRead(addressCodec address.Codec, params types.Params, agent types.Agent) error {
	if err := validateStoredAddress(addressCodec, "agent owner", agent.Owner); err != nil {
		return err
	}
	if err := validateStoredTextLength("agent name", agent.Name, params.MaxAgentNameLength, true); err != nil {
		return err
	}
	if err := validateStoredTextLength("agent summary", agent.Summary, params.MaxAgentSummaryLength, false); err != nil {
		return err
	}
	if err := validateStoredTextLength("agent_type", agent.AgentType, params.MaxAgentTypeLength, true); err != nil {
		return err
	}
	if err := validateStoredTextLength("agent cover_uri", agent.CoverUri, params.MaxCoverUriLength, false); err != nil {
		return err
	}
	if err := validateStoredTextLength("agent metadata_uri", agent.MetadataUri, params.MaxMetadataUriLength, false); err != nil {
		return err
	}
	if agent.CreatedAt < 0 || agent.UpdatedAt < agent.CreatedAt {
		// created_at/updated_at 是 Agent 审计顺序；时间轴倒退代表存量状态损坏，不能交给前端自行猜测。
		return types.ErrInternal.Wrap("invalid stored agent timestamps: created_at must be non-negative and updated_at must not precede it")
	}
	if err := types.ValidateAgentBilling(agent.BillingMode, agent.PriceUor, agent.BaseUor, agent.InputTokenRateUor, agent.OutputTokenRateUor, agent.TokenRateUnit); err != nil {
		// 计费字段会被 Run 创建读取；查询层不能把不可结算的 Agent 当作正常目录项返回给前端。
		return types.ErrInternal.Wrapf("invalid stored agent billing: %v", err)
	}
	if !types.IsValidRegistryStatus(agent.Status) {
		// 未知状态无法被列表筛选、Run 创建和前端按钮逻辑解释，必须按存量状态损坏处理。
		return types.ErrInternal.Wrapf("invalid stored agent status: %s", agent.Status)
	}
	return nil
}

func validateStoredWorkflowForRead(addressCodec address.Codec, params types.Params, workflow types.Workflow) error {
	if err := validateStoredAddress(addressCodec, "workflow owner", workflow.Owner); err != nil {
		return err
	}
	if err := validateStoredTextLength("workflow name", workflow.Name, params.MaxWorkflowNameLength, true); err != nil {
		return err
	}
	if err := validateStoredTextLength("workflow summary", workflow.Summary, params.MaxWorkflowSummaryLength, false); err != nil {
		return err
	}
	if err := validateStoredTextLength("workflow metadata_uri", workflow.MetadataUri, params.MaxMetadataUriLength, false); err != nil {
		return err
	}
	if workflow.CreatedAt < 0 || workflow.UpdatedAt < workflow.CreatedAt {
		return types.ErrInternal.Wrap("invalid stored workflow timestamps: created_at must be non-negative and updated_at must not precede it")
	}
	if err := amount.ValidatePositiveUORCoin("price_uor", workflow.PriceUor); err != nil {
		// Workflow Run 会按 price_uor 托管 OR；查询层不能暴露无法结算的坏目录项。
		return types.ErrInternal.Wrapf("invalid stored workflow price_uor: %v", err)
	}
	if workflow.StepCount == 0 {
		return types.ErrInternal.Wrap("invalid stored workflow step_count: must be positive")
	}
	if !types.IsValidRegistryStatus(workflow.Status) {
		return types.ErrInternal.Wrapf("invalid stored workflow status: %s", workflow.Status)
	}
	return nil
}

// validateStoredUTF8 拒绝无法被 JSON/API 无损表示的存量字符串。
func validateStoredUTF8(label string, value string) error {
	if !utf8.ValidString(value) {
		// 这里的值来自链状态，而非当前请求；必须返回 internal，不能把数据损坏归因给查询者。
		return types.ErrInternal.Wrapf("invalid stored %s: must be valid UTF-8", label)
	}
	return nil
}

// validateStoredTextLength 对已经落库的文本执行与写入口一致的 rune 长度校验。
// 失败说明旧版本、错误迁移或直接写库破坏了状态，因此必须返回 ErrInternal，不能归咎当前查询者。
func validateStoredTextLength(label string, value string, max uint64, required bool) error {
	if err := validateStoredUTF8(label, value); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(value)
	if required && trimmed == "" {
		return types.ErrInternal.Wrapf("invalid stored %s: cannot be empty", label)
	}
	if max == 0 {
		// 当前版本 Params.Validate 会拒绝零上限；这里仍显式失败，避免未来调用方绕过参数校验后无意关闭读路径边界。
		return types.ErrInternal.Wrapf("invalid stored %s limit: must be positive", label)
	}
	if uint64(utf8.RuneCountInString(trimmed)) > max {
		return types.ErrInternal.Wrapf("invalid stored %s: length exceeds %d", label, max)
	}
	return nil
}

// validateTextLength 按 rune 长度校验用户可见文本，避免中文被字节长度误伤。
func validateTextLength(label string, value string, max uint64, required bool) error {
	if !utf8.ValidString(value) {
		// Go 的 RuneCount 会把非法字节当成 RuneError 计数，不会替我们拒绝非法 UTF-8。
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

func validatePriceUOR(priceUOR sdk.Coin) error {
	if err := amount.ValidatePositiveUORCoin("price_uor", priceUOR); err != nil {
		return types.ErrInvalidAmount.Wrap(err.Error())
	}
	return nil
}

// validateAgentBilling 校验 Agent 的 OR 计费参数；开发阶段要求调用方显式填写 fixed 或 token。
func validateAgentBilling(mode string, priceUOR sdk.Coin, baseUOR sdk.Coin, inputRateUOR sdk.Coin, outputRateUOR sdk.Coin, tokenRateUnit uint64) error {
	if err := types.ValidateAgentBilling(mode, priceUOR, baseUOR, inputRateUOR, outputRateUOR, tokenRateUnit); err != nil {
		return types.ErrInvalidAmount.Wrap(err.Error())
	}
	return nil
}

// canonicalOptionalUOR 把 proto3 未设置的 Coin 零值规范成 0uor；非空 Coin 保持原样交给严格校验。
func canonicalOptionalUOR(coin sdk.Coin) sdk.Coin {
	if coin.Denom == "" && (coin.Amount.IsNil() || coin.Amount.IsZero()) {
		return amount.ZeroUORCoin()
	}
	return coin
}

func validateStatus(status string) error {
	if !types.IsValidRegistryStatus(status) {
		return types.ErrInvalidRequest.Wrapf("status must be one of %s", strings.Join([]string{
			types.RegistryStatusActive,
			types.RegistryStatusPaused,
			types.RegistryStatusDisabled,
		}, ", "))
	}
	return nil
}

func validateAgentCreateMsg(addressCodec address.Codec, params types.Params, msg *types.MsgRegisterAgent) error {
	if msg == nil {
		return types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	if err := validateAddress(addressCodec, "creator", msg.Creator); err != nil {
		return err
	}
	if err := validateTextLength("name", msg.Name, params.MaxAgentNameLength, true); err != nil {
		return err
	}
	if err := validateTextLength("summary", msg.Summary, params.MaxAgentSummaryLength, false); err != nil {
		return err
	}
	if err := validateTextLength("agent_type", msg.AgentType, params.MaxAgentTypeLength, true); err != nil {
		// agent_type 是目录分类和前端筛选字段，必须明确填写并受链上 Params 限制。
		return err
	}
	if err := validateTextLength("cover_uri", msg.CoverUri, params.MaxCoverUriLength, false); err != nil {
		return err
	}
	if err := validateTextLength("metadata_uri", msg.MetadataUri, params.MaxMetadataUriLength, false); err != nil {
		return err
	}
	return validateAgentBilling(msg.BillingMode, msg.PriceUor, canonicalOptionalUOR(msg.BaseUor), canonicalOptionalUOR(msg.InputTokenRateUor), canonicalOptionalUOR(msg.OutputTokenRateUor), msg.TokenRateUnit)
}

func validateAgentUpdateMsg(addressCodec address.Codec, params types.Params, msg *types.MsgUpdateAgent) error {
	if msg == nil {
		return types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	if err := validateAddress(addressCodec, "creator", msg.Creator); err != nil {
		return err
	}
	if msg.AgentId == 0 {
		return types.ErrInvalidRequest.Wrap("agent_id must be positive")
	}
	if err := validateTextLength("name", msg.Name, params.MaxAgentNameLength, true); err != nil {
		return err
	}
	if err := validateTextLength("summary", msg.Summary, params.MaxAgentSummaryLength, false); err != nil {
		return err
	}
	if err := validateTextLength("cover_uri", msg.CoverUri, params.MaxCoverUriLength, false); err != nil {
		return err
	}
	if err := validateTextLength("metadata_uri", msg.MetadataUri, params.MaxMetadataUriLength, false); err != nil {
		return err
	}
	if err := validateAgentBilling(msg.BillingMode, msg.PriceUor, canonicalOptionalUOR(msg.BaseUor), canonicalOptionalUOR(msg.InputTokenRateUor), canonicalOptionalUOR(msg.OutputTokenRateUor), msg.TokenRateUnit); err != nil {
		return err
	}
	return validateStatus(msg.Status)
}

func validateWorkflowCreateMsg(addressCodec address.Codec, params types.Params, msg *types.MsgRegisterWorkflow) error {
	if msg == nil {
		return types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	if err := validateAddress(addressCodec, "creator", msg.Creator); err != nil {
		return err
	}
	if err := validateTextLength("name", msg.Name, params.MaxWorkflowNameLength, true); err != nil {
		return err
	}
	if err := validateTextLength("summary", msg.Summary, params.MaxWorkflowSummaryLength, false); err != nil {
		return err
	}
	if err := validateTextLength("metadata_uri", msg.MetadataUri, params.MaxMetadataUriLength, false); err != nil {
		return err
	}
	if err := validatePriceUOR(msg.PriceUor); err != nil {
		return err
	}
	if msg.StepCount == 0 {
		return types.ErrInvalidRequest.Wrap("step_count must be positive")
	}
	return nil
}

func validateWorkflowUpdateMsg(addressCodec address.Codec, params types.Params, msg *types.MsgUpdateWorkflow) error {
	if msg == nil {
		return types.ErrInvalidRequest.Wrap("message cannot be nil")
	}
	if err := validateAddress(addressCodec, "creator", msg.Creator); err != nil {
		return err
	}
	if msg.WorkflowId == 0 {
		return types.ErrInvalidRequest.Wrap("workflow_id must be positive")
	}
	if err := validateTextLength("name", msg.Name, params.MaxWorkflowNameLength, true); err != nil {
		return err
	}
	if err := validateTextLength("summary", msg.Summary, params.MaxWorkflowSummaryLength, false); err != nil {
		return err
	}
	if err := validateTextLength("metadata_uri", msg.MetadataUri, params.MaxMetadataUriLength, false); err != nil {
		return err
	}
	if err := validatePriceUOR(msg.PriceUor); err != nil {
		return err
	}
	if msg.StepCount == 0 {
		return types.ErrInvalidRequest.Wrap("step_count must be positive")
	}
	if err := validateStatus(msg.Status); err != nil {
		return err
	}
	return nil
}

func validateUniqueRegistryID(label string, seen map[uint64]struct{}, id uint64) error {
	if id == 0 {
		return types.ErrInvalidRequest.Wrapf("%s id must be positive", label)
	}
	if _, ok := seen[id]; ok {
		return types.ErrInvalidRequest.Wrapf("duplicated %s id %d", label, id)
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

func validateGenesisStatus(label string, id uint64, status string) error {
	if err := validateStatus(status); err != nil {
		return fmt.Errorf("%s %d: %w", label, id, err)
	}
	return nil
}
