package types

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	sdkmath "cosmossdk.io/math"
	addresscodec "github.com/cosmos/cosmos-sdk/codec/address"
	"orchain/internal/amount"
	registrytypes "orchain/x/registry/types"
)

var genesisAddressCodec = addresscodec.NewBech32Codec("origins")

// DefaultGenesis 返回默认 genesis state。
// 默认链不预置授权、Run 或消费流水；这些业务事实都必须由真实交易创建。
// Bank 是唯一 OR 余额来源，因此 Run genesis 只保存授权与计费审计状态，不保存任何托管余额。
func DefaultGenesis() *GenesisState {
	return &GenesisState{
		Params:                DefaultParams(),
		Runs:                  []Run{},
		NextRunId:             1,
		Authorizations:        []RunSpendAuthorization{},
		CurrentAuthorizations: []CurrentRunAuthorization{},
		RunUsageCharges:       []RunUsageCharge{},
		NextAuthorizationId:   1,
	}
}

// Validate 校验 Run、授权和消费流水的字段不变量。
// Bank 钱包余额属于跨模块状态，不能在这里只凭 Run genesis 猜测；
// 本函数只验证可以由本模块快照独立证明的授权引用、计费模式和累计值一致性。
func (gs GenesisState) Validate() error {
	if err := gs.Params.Validate(); err != nil {
		return err
	}

	authorizationsByID := make(map[uint64]RunSpendAuthorization, len(gs.Authorizations))
	var maxAuthorizationID uint64
	for _, authorization := range gs.Authorizations {
		if authorization.AuthorizationId == 0 {
			return fmt.Errorf("authorization_id must be positive")
		}
		if _, exists := authorizationsByID[authorization.AuthorizationId]; exists {
			return fmt.Errorf("duplicated authorization_id %d", authorization.AuthorizationId)
		}
		if err := validateGenesisAuthorizationAddress(authorization.AuthorizationId, authorization.Owner); err != nil {
			return err
		}
		if err := amount.ValidatePositiveUORCoin("spend_limit_uor", authorization.SpendLimitUor); err != nil {
			return fmt.Errorf("authorization %d invalid spend_limit_uor: %w", authorization.AuthorizationId, err)
		}
		if err := amount.ValidateNonNegativeUORCoin("spent_uor", authorization.SpentUor); err != nil {
			return fmt.Errorf("authorization %d invalid spent_uor: %w", authorization.AuthorizationId, err)
		}
		if authorization.SpentUor.Amount.GT(authorization.SpendLimitUor.Amount) {
			return fmt.Errorf("authorization %d spent_uor exceeds spend_limit_uor", authorization.AuthorizationId)
		}
		if authorization.CreatedAt < 0 || authorization.UpdatedAt < authorization.CreatedAt ||
			authorization.ExpiresAt <= authorization.CreatedAt {
			return fmt.Errorf("authorization %d timestamps are invalid", authorization.AuthorizationId)
		}
		if authorization.RevokedAt < 0 ||
			(authorization.RevokedAt > 0 && (authorization.RevokedAt < authorization.CreatedAt || authorization.RevokedAt > authorization.UpdatedAt)) {
			return fmt.Errorf("authorization %d revoked_at is invalid", authorization.AuthorizationId)
		}
		authorizationsByID[authorization.AuthorizationId] = authorization
		if authorization.AuthorizationId > maxAuthorizationID {
			maxAuthorizationID = authorization.AuthorizationId
		}
	}
	if gs.NextAuthorizationId == 0 {
		return fmt.Errorf("next_authorization_id must be positive")
	}
	if gs.NextAuthorizationId <= maxAuthorizationID {
		return fmt.Errorf("next_authorization_id must be greater than existing max authorization_id %d", maxAuthorizationID)
	}

	currentOwners := make(map[string]struct{}, len(gs.CurrentAuthorizations))
	for _, current := range gs.CurrentAuthorizations {
		if err := validateGenesisAuthorizationAddress(current.AuthorizationId, current.Owner); err != nil {
			return err
		}
		if _, exists := currentOwners[current.Owner]; exists {
			return fmt.Errorf("duplicated current authorization owner %s", current.Owner)
		}
		authorization, exists := authorizationsByID[current.AuthorizationId]
		if !exists {
			return fmt.Errorf("current authorization for %s references missing authorization_id %d", current.Owner, current.AuthorizationId)
		}
		if authorization.Owner != current.Owner {
			return fmt.Errorf("current authorization owner %s does not match authorization_id %d", current.Owner, current.AuthorizationId)
		}
		currentOwners[current.Owner] = struct{}{}
	}

	seenRuns := make(map[uint64]struct{}, len(gs.Runs))
	runsByID := make(map[uint64]Run, len(gs.Runs))
	var maxRunID uint64
	for _, run := range gs.Runs {
		if err := validateGenesisRun(gs.Params, run, seenRuns); err != nil {
			return err
		}
		authorization, exists := authorizationsByID[run.AuthorizationId]
		if !exists {
			return fmt.Errorf("run %d references missing authorization_id %d", run.RunId, run.AuthorizationId)
		}
		if authorization.Owner != run.Creator {
			return fmt.Errorf("run %d creator does not match authorization owner", run.RunId)
		}
		runsByID[run.RunId] = run
		if run.RunId > maxRunID {
			maxRunID = run.RunId
		}
	}
	if gs.NextRunId == 0 {
		return fmt.Errorf("next_run_id must be positive")
	}
	if gs.NextRunId <= maxRunID {
		return fmt.Errorf("next_run_id must be greater than existing max run_id %d", maxRunID)
	}

	type chargeKey struct {
		runID    uint64
		sequence uint64
	}
	chargesByKey := make(map[chargeKey]RunUsageCharge, len(gs.RunUsageCharges))
	runSums := make(map[uint64]sdkmath.Int, len(gs.Runs))
	authorizationSums := make(map[uint64]sdkmath.Int, len(gs.Authorizations))
	for _, charge := range gs.RunUsageCharges {
		run, exists := runsByID[charge.RunId]
		if !exists {
			return fmt.Errorf("charge references missing run_id %d", charge.RunId)
		}
		authorization, exists := authorizationsByID[charge.AuthorizationId]
		if !exists {
			return fmt.Errorf("charge references missing authorization_id %d", charge.AuthorizationId)
		}
		if run.AuthorizationId != charge.AuthorizationId {
			return fmt.Errorf("charge run %d authorization_id mismatch", charge.RunId)
		}
		key := chargeKey{runID: charge.RunId, sequence: charge.UsageSequence}
		if _, exists := chargesByKey[key]; exists {
			return fmt.Errorf("duplicated charge for run_id %d usage_sequence %d", charge.RunId, charge.UsageSequence)
		}
		if registrytypes.NormalizeAgentBillingMode(run.BillingMode) == registrytypes.AgentBillingModeToken && charge.UsageSequence == 0 {
			return fmt.Errorf("token run %d charge usage_sequence must be positive", charge.RunId)
		}
		if registrytypes.NormalizeAgentBillingMode(run.BillingMode) == registrytypes.AgentBillingModeFixed && charge.UsageSequence != 0 {
			return fmt.Errorf("fixed run %d charge usage_sequence must be zero", charge.RunId)
		}
		if err := amount.ValidatePositiveUORCoin("charged_uor", charge.ChargedUor); err != nil {
			return fmt.Errorf("charge run %d sequence %d invalid charged_uor: %w", charge.RunId, charge.UsageSequence, err)
		}
		if err := amount.ValidatePositiveUORCoin("run_charged_uor", charge.RunChargedUor); err != nil {
			return fmt.Errorf("charge run %d sequence %d invalid run_charged_uor: %w", charge.RunId, charge.UsageSequence, err)
		}
		if err := amount.ValidatePositiveUORCoin("authorization_spent_uor", charge.AuthorizationSpentUor); err != nil {
			return fmt.Errorf("charge run %d sequence %d invalid authorization_spent_uor: %w", charge.RunId, charge.UsageSequence, err)
		}
		if charge.AuthorizationSpentUor.Amount.GT(authorization.SpentUor.Amount) {
			return fmt.Errorf("charge run %d sequence %d exceeds final authorization spent_uor", charge.RunId, charge.UsageSequence)
		}
		if charge.ChargedAt < 0 || charge.ChargedAt < run.CreatedAt {
			return fmt.Errorf("charge run %d sequence %d charged_at is invalid", charge.RunId, charge.UsageSequence)
		}
		if err := validateGenesisTextLength("charge", charge.RunId, "result_hash", charge.ResultHash, 128, true); err != nil {
			return err
		}
		runSum := runSums[charge.RunId]
		if runSum.IsNil() {
			runSum = sdkmath.ZeroInt()
		}
		runSum, err := runSum.SafeAdd(charge.ChargedUor.Amount)
		if err != nil {
			return fmt.Errorf("run %d charge sum overflow: %w", charge.RunId, err)
		}
		runSums[charge.RunId] = runSum
		authorizationSum := authorizationSums[charge.AuthorizationId]
		if authorizationSum.IsNil() {
			authorizationSum = sdkmath.ZeroInt()
		}
		authorizationSum, err = authorizationSum.SafeAdd(charge.ChargedUor.Amount)
		if err != nil {
			return fmt.Errorf("authorization %d charge sum overflow: %w", charge.AuthorizationId, err)
		}
		authorizationSums[charge.AuthorizationId] = authorizationSum
		chargesByKey[key] = charge
	}
	for runID, run := range runsByID {
		runSum := runSums[runID]
		if runSum.IsNil() {
			runSum = sdkmath.ZeroInt()
		}
		if !runSum.Equal(run.ChargedUor.Amount) {
			return fmt.Errorf("run %d charged_uor does not equal charge sum", runID)
		}
		mode := registrytypes.NormalizeAgentBillingMode(run.BillingMode)
		if mode == registrytypes.AgentBillingModeFixed {
			_, hasFixedCharge := chargesByKey[chargeKey{runID: runID, sequence: 0}]
			if hasFixedCharge != (run.Status == RunStatusCompleted) {
				return fmt.Errorf("fixed run %d charge presence does not match completed status", runID)
			}
			continue
		}
		for sequence := uint64(1); sequence <= run.LastUsageSequence; sequence++ {
			charge, exists := chargesByKey[chargeKey{runID: runID, sequence: sequence}]
			if !exists {
				return fmt.Errorf("token run %d missing usage_sequence %d", runID, sequence)
			}
			if sequence == run.LastUsageSequence {
				if charge.CumulativeInputTokens != run.InputTokens || charge.CumulativeOutputTokens != run.OutputTokens ||
					!charge.RunChargedUor.Equal(run.ChargedUor) {
					return fmt.Errorf("token run %d last charge does not match Run cumulative state", runID)
				}
			}
			if sequence == math.MaxUint64 {
				break
			}
		}
	}
	for authorizationID, authorization := range authorizationsByID {
		sum := authorizationSums[authorizationID]
		if sum.IsNil() {
			sum = sdkmath.ZeroInt()
		}
		if !sum.Equal(authorization.SpentUor.Amount) {
			return fmt.Errorf("authorization %d spent_uor does not equal charge sum", authorizationID)
		}
	}
	return nil
}

func validateGenesisAuthorizationAddress(authorizationID uint64, value string) error {
	addressBytes, err := genesisAddressCodec.StringToBytes(value)
	if err != nil {
		return fmt.Errorf("authorization %d owner is not a valid origins address: %w", authorizationID, err)
	}
	if len(addressBytes) != evmAccountAddressLength {
		return fmt.Errorf("authorization %d owner must decode to %d bytes", authorizationID, evmAccountAddressLength)
	}
	if bytes.Equal(addressBytes, make([]byte, evmAccountAddressLength)) {
		return fmt.Errorf("authorization %d owner must not be the zero address", authorizationID)
	}
	return nil
}

func validateGenesisRun(_ Params, run Run, seenRuns map[uint64]struct{}) error {
	if run.RunId == 0 {
		return fmt.Errorf("run_id must be positive")
	}
	if _, ok := seenRuns[run.RunId]; ok {
		return fmt.Errorf("duplicated run_id %d", run.RunId)
	}
	seenRuns[run.RunId] = struct{}{}
	if err := validateGenesisRunAddress(run.RunId, "creator", run.Creator); err != nil {
		return err
	}
	if err := validateGenesisRunAddress(run.RunId, "payee", run.Payee); err != nil {
		return err
	}
	if !IsValidRunType(run.RunType) {
		return fmt.Errorf("run %d run_type is invalid", run.RunId)
	}
	if run.TargetId == 0 {
		return fmt.Errorf("run %d target_id must be positive", run.RunId)
	}
	if run.CreatedAt < 0 || run.UpdatedAt < run.CreatedAt {
		return fmt.Errorf("run %d timestamps are invalid", run.RunId)
	}
	if run.ExpiresAt <= run.CreatedAt {
		// Genesis 导入必须保留每条 Run 创建时已固化的绝对过期时间，
		// 不能在启动时用当前 Params 重算，否则治理改参会追溯改变历史任务。
		return fmt.Errorf("run %d expires_at must be greater than created_at", run.RunId)
	}
	if run.CreatedHeight < 0 {
		return fmt.Errorf("run %d created_height must not be negative", run.RunId)
	}
	if err := validateGenesisTextLength("run", run.RunId, "input_hash", run.InputHash, 128, true); err != nil {
		return err
	}
	// URI 长度参数约束新写入请求；历史 Run 可能由更宽的旧参数创建，Genesis 不能因治理降限而拒绝导出。
	if err := validateGenesisTextLength("run", run.RunId, "input_uri", run.InputUri, 0, true); err != nil {
		return err
	}
	if run.AuthorizationId == 0 {
		return fmt.Errorf("run %d authorization_id must be positive", run.RunId)
	}
	if err := amount.ValidateNonNegativeUORCoin("price_uor", run.PriceUor); err != nil {
		return fmt.Errorf("run %d invalid price_uor: %w", run.RunId, err)
	}
	if err := amount.ValidateNonNegativeUORCoin("charged_uor", run.ChargedUor); err != nil {
		return fmt.Errorf("run %d invalid charged_uor: %w", run.RunId, err)
	}
	if !IsValidRunStatus(run.Status) {
		return fmt.Errorf("run %d status is invalid", run.RunId)
	}
	if run.Status == RunStatusPending && strings.TrimSpace(run.Operator) != "" {
		return fmt.Errorf("run %d operator must be empty for pending status", run.RunId)
	}
	if run.Status != RunStatusPending && strings.TrimSpace(run.Operator) == "" {
		return fmt.Errorf("run %d operator cannot be empty for %s status", run.RunId, run.Status)
	}
	if strings.TrimSpace(run.Operator) != "" {
		if err := validateGenesisRunAddress(run.RunId, "operator", run.Operator); err != nil {
			return err
		}
	}
	if err := validateGenesisBillingSnapshot(run); err != nil {
		return fmt.Errorf("run %d %w", run.RunId, err)
	}
	return validateGenesisRunStateAccounting(run)
}

func validateGenesisRunAddress(runID uint64, field string, value string) error {
	addressBytes, err := genesisAddressCodec.StringToBytes(value)
	if err != nil {
		return fmt.Errorf("run %d %s is not a valid origins address: %w", runID, field, err)
	}
	if len(addressBytes) != evmAccountAddressLength {
		// Run 的三类 actor 都会进入 EVM 权限或事件路径，Genesis 也必须保持 20 字节映射不变量。
		return fmt.Errorf("run %d %s must decode to %d bytes", runID, field, evmAccountAddressLength)
	}
	if bytes.Equal(addressBytes, make([]byte, evmAccountAddressLength)) {
		// 零地址没有可用签名私钥，作为 creator/payee/operator 会分别让扣款授权、
		// 收款归属或回写权限失控；Genesis 必须在 InitGenesis 写状态前统一拒绝。
		return fmt.Errorf("run %d %s must not be the zero address", runID, field)
	}
	return nil
}

func validateGenesisBillingSnapshot(run Run) error {
	mode := registrytypes.NormalizeAgentBillingMode(run.BillingMode)
	switch mode {
	case registrytypes.AgentBillingModeFixed:
		for _, field := range []struct {
			label string
			check func() error
		}{
			{label: "base_uor", check: func() error { return amount.ValidateNonNegativeUORCoin("base_uor", run.BaseUor) }},
			{label: "input_token_rate_uor", check: func() error { return amount.ValidateNonNegativeUORCoin("input_token_rate_uor", run.InputTokenRateUor) }},
			{label: "output_token_rate_uor", check: func() error {
				return amount.ValidateNonNegativeUORCoin("output_token_rate_uor", run.OutputTokenRateUor)
			}},
		} {
			if err := field.check(); err != nil {
				return fmt.Errorf("invalid %s: %w", field.label, err)
			}
		}
		if err := amount.ValidatePositiveUORCoin("price_uor", run.PriceUor); err != nil {
			return fmt.Errorf("invalid fixed price_uor: %w", err)
		}
		if !run.BaseUor.IsZero() || !run.InputTokenRateUor.IsZero() || !run.OutputTokenRateUor.IsZero() || run.TokenRateUnit != 0 {
			return fmt.Errorf("fixed billing token rate snapshot must be zero")
		}
	case registrytypes.AgentBillingModeToken:
		if run.RunType != RunTypeAgent {
			return fmt.Errorf("token billing snapshot is only valid for agent runs")
		}
		// Token Run 可以不收基础费，但必须保存带 uor denom 的规范非负 Coin；
		// 两种 Token 费率仍保持正数约束，不能把零基础费扩展成零费率。
		if err := amount.ValidateNonNegativeUORCoin("base_uor", run.BaseUor); err != nil {
			return fmt.Errorf("invalid base_uor: %w", err)
		}
		for _, field := range []struct {
			label string
			check func() error
		}{
			{label: "input_token_rate_uor", check: func() error { return amount.ValidatePositiveUORCoin("input_token_rate_uor", run.InputTokenRateUor) }},
			{label: "output_token_rate_uor", check: func() error { return amount.ValidatePositiveUORCoin("output_token_rate_uor", run.OutputTokenRateUor) }},
		} {
			if err := field.check(); err != nil {
				return fmt.Errorf("invalid %s: %w", field.label, err)
			}
		}
		if run.TokenRateUnit == 0 {
			return fmt.Errorf("token_rate_unit must be positive")
		}
		if !run.PriceUor.IsZero() {
			// Token Run 的费用只能由累计 Token 和价格快照确定性推导，
			// price_uor 非零会形成第二套可被误用的固定价格来源，因此必须拒绝。
			return fmt.Errorf("token billing price_uor must be zero")
		}
	default:
		return fmt.Errorf("billing_mode must be fixed or token")
	}
	return nil
}

func validateGenesisRunStateAccounting(run Run) error {
	hasResult := run.Status == RunStatusCompleted
	hasUsage := run.InputTokens != 0 || run.OutputTokens != 0
	if hasResult {
		if err := validateGenesisTextLength("run", run.RunId, "result_uri", run.ResultUri, 0, true); err != nil {
			return err
		}
		if err := validateGenesisTextLength("run", run.RunId, "result_hash", run.ResultHash, 128, true); err != nil {
			return err
		}
	} else if strings.TrimSpace(run.ResultUri) != "" || strings.TrimSpace(run.ResultHash) != "" {
		return fmt.Errorf("run %d result metadata must be empty for %s status", run.RunId, run.Status)
	}

	mode := registrytypes.NormalizeAgentBillingMode(run.BillingMode)
	if mode == registrytypes.AgentBillingModeToken {
		if hasUsage && run.LastUsageSequence == 0 {
			return fmt.Errorf("run %d token usage requires a positive last_usage_sequence", run.RunId)
		}
		if !hasUsage && run.LastUsageSequence != 0 {
			return fmt.Errorf("run %d last_usage_sequence requires cumulative token usage", run.RunId)
		}
		if hasUsage && run.ChargedUor.Amount.LT(run.BaseUor.Amount) {
			// 首笔 Token 用量一定包含一次基础费；该下界可独立验证，
			// 精确累计公式由 Keeper 在导入消费流水时进一步核对。
			return fmt.Errorf("run %d charged_uor must cover base_uor after token usage", run.RunId)
		}
	} else if mode == registrytypes.AgentBillingModeFixed {
		if hasUsage {
			return fmt.Errorf("run %d token usage must be empty for fixed billing", run.RunId)
		}
		if run.LastUsageSequence != 0 {
			return fmt.Errorf("run %d fixed last_usage_sequence must be zero", run.RunId)
		}
		if hasResult && !run.ChargedUor.Equal(run.PriceUor) {
			return fmt.Errorf("run %d fixed charged_uor must equal price_uor after completion", run.RunId)
		}
	}

	switch run.Status {
	case RunStatusPending, RunStatusRunning:
		if mode == registrytypes.AgentBillingModeFixed && !run.ChargedUor.IsZero() {
			return fmt.Errorf("run %d fixed %s status cannot already be charged", run.RunId, run.Status)
		}
	case RunStatusCompleted:
	case RunStatusFailed:
		if mode == registrytypes.AgentBillingModeFixed && !run.ChargedUor.IsZero() {
			// Fixed Run 只在成功交付结果时扣费，失败状态不能携带任何费用。
			return fmt.Errorf("run %d failed fixed run cannot be charged", run.RunId)
		}
	}
	return nil
}

func validateGenesisTextLength(entity string, id uint64, field string, value string, max uint64, required bool) error {
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s %d %s must be valid UTF-8", entity, id, field)
	}
	trimmed := strings.TrimSpace(value)
	if value != trimmed {
		return fmt.Errorf("%s %d %s must not contain surrounding whitespace", entity, id, field)
	}
	if required && trimmed == "" {
		return fmt.Errorf("%s %d %s cannot be empty", entity, id, field)
	}
	if max > 0 && uint64(utf8.RuneCountInString(trimmed)) > max {
		return fmt.Errorf("%s %d %s length exceeds %d", entity, id, field, max)
	}
	return nil
}
