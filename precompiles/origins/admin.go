package origins

import (
	_ "embed"
	"fmt"

	"cosmossdk.io/core/address"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/ethereum/go-ethereum/crypto"

	tk "orchain/x/ortokenomics/keeper"
	tt "orchain/x/ortokenomics/types"
	rk "orchain/x/registry/keeper"
	rt "orchain/x/registry/types"
	sk "orchain/x/resource/keeper"
	st "orchain/x/resource/types"
	uk "orchain/x/run/keeper"
	ut "orchain/x/run/types"
)

// 管理接口独立于普通业务 ABI，避免给用户侧预编译隐式增加管理权限。
//
//go:embed admin.abi.json
var AdminABIJSON string
var AdminABI = mustParseABI(AdminABIJSON)

// adminBridge 不另建权限表。读取真实 Keeper 的当前参数，写入全部走已有 MsgServer。
type adminBridge struct {
	*Precompile
	registry rk.Keeper
	run      uk.Keeper
	resource sk.Keeper
	token    tk.Keeper
}

// 每个写入都明确绑定一种读取结果，签名者不能用其他配置的快照替代。
var adminReads = map[string]string{
	"updateRegistryParams": "getRegistryParams", "updateRunParams": "getRunParams",
	"updateResourceParams": "getResourceParams", "updateTokenomicsParams": "getTokenomicsParams",
	"setRewardPaused": "getTokenomicsParams", "proposeAdmin": "getAdmin", "acceptAdmin": "getAdmin",
}

// NewAdminPrecompile 将管理接口注册到独立地址，按 ABI 的 view 标志区分只读和写入操作。
// 四个 Keeper 与原生交易共享同一份状态，避免出现两份管理员名单或两套参数。
func NewAdminPrecompile(codec address.Codec, r rk.Keeper, u uk.Keeper, s sk.Keeper, t tk.Keeper) *Precompile {
	p := newPrecompile("admin", AdminAddress, AdminABI, codec, KeeperSet{})
	bridge := adminBridge{p, r, u, s, t}
	for name, m := range AdminABI.Methods {
		p.readOnly[name] = m.IsConstant()
		p.executors[name] = bridge.execute
	}
	return p
}

// 只放行已实现的写方法。供执行器兼任管理员时的 Ante 精确检查使用。
func AdminWriteMethod(input []byte) string {
	method, err := AdminABI.MethodById(input)
	if err != nil || adminReads[method.Name] == "" {
		return ""
	}
	return method.Name
}

// 以 ABI 原始返回字节计算快照，不依赖浏览器的 JSON 键顺序和数字格式。
// 同一参数在签名和入块之间被修改时必须拒绝，防止全量更新意外覆盖他人的改动。
func checkAdminSnapshot(expected [32]byte, raw []byte) error {
	if crypto.Keccak256Hash(raw) != expected {
		return fmt.Errorf("ORIGIN_STALE_PARAMS: refresh before signing")
	}
	return nil
}

func (b adminBridge) execute(ctx sdk.Context, db vm.StateDB, c *vm.Contract, m *abi.Method, args []any) ([]byte, error) {
	if m.IsConstant() {
		return b.read(ctx, m.Name)
	}
	getter, ok := adminReads[m.Name]
	if !ok {
		return nil, fmt.Errorf("ORIGIN_INVALID_ARGUMENT: unknown admin operation")
	}
	signer, err := b.callerBech32(c)
	if err != nil {
		return nil, err
	}
	// 候选人只有接受提名的权利，MsgServer 会在同一上下文再次验证实际身份。
	if m.Name != "acceptAdmin" {
		if err := b.token.RequireAdmin(ctx, signer); err != nil {
			return nil, fmt.Errorf("ORIGIN_UNAUTHORIZED: %w", err)
		}
	}
	raw, err := b.read(ctx, getter)
	if err != nil {
		return nil, err
	}
	if err = checkAdminSnapshot(args[0].([32]byte), raw); err != nil {
		return nil, err
	}
	if err = b.write(ctx, signer, m.Name, args[1:]); err != nil {
		return nil, err
	}
	// 日志与状态共享 EVM 缓存，发生回滚时两者一起撤销。
	return nil, b.emitEvent(ctx, db, "AdminAction", []common.Hash{addressTopic(c.Caller())}, m.Name)
}

// 只读路径严格按链上数据返回，不使用默认配置替代读取失败。候选人为空时以零地址表达。
func (b adminBridge) read(ctx sdk.Context, name string) ([]byte, error) {
	pack := AdminABI.Methods[name].Outputs.Pack
	switch name {
	case "getAdmin":
		a, e := b.token.Admin.Get(ctx)
		if e != nil {
			return nil, e
		}
		admin, e := b.bech32ToEVMAddress(a)
		if e != nil {
			return nil, e
		}
		candidate, e := b.token.PendingAdmin.Get(ctx)
		if e != nil {
			return nil, e
		}
		var pending common.Address
		if candidate != "" {
			pending, e = b.bech32ToEVMAddress(candidate)
			if e != nil {
				return nil, e
			}
		}
		return pack(admin, pending)
	case "getRegistryParams":
		p, e := b.registry.Params.Get(ctx)
		if e != nil {
			return nil, e
		}
		return pack(p.MaxAgentNameLength, p.MaxAgentSummaryLength, p.MaxWorkflowNameLength, p.MaxWorkflowSummaryLength, p.MaxAgentTypeLength, p.MaxCoverUriLength, p.MaxMetadataUriLength)
	case "getRunParams":
		p, e := b.run.Params.Get(ctx)
		if e != nil {
			return nil, e
		}
		op, e := b.bech32ToEVMAddress(p.DefaultRunOperator)
		if e != nil {
			return nil, e
		}
		return pack(p.MaxInputUriLength, p.MaxResultUriLength, p.RunTimeoutSeconds, op)
	case "getResourceParams":
		p, e := b.resource.Params.Get(ctx)
		if e != nil {
			return nil, e
		}
		op, e := b.bech32ToEVMAddress(p.DefaultResourceOperator)
		if e != nil {
			return nil, e
		}
		return pack(p.MaxResourceNameLength, p.MaxRegionLength, op, p.ActivationTimeoutSeconds, p.MaxMonthPeriodCount, p.MaxYearPeriodCount)
	case "getTokenomicsParams":
		p, e := b.token.Params.Get(ctx)
		if e != nil {
			return nil, e
		}
		state, e := b.token.RewardState.Get(ctx)
		if e != nil {
			return nil, e
		}
		return pack(p.MintDenom, p.RewardEpochSeconds, p.StakeUnitUor, p.BaseEpochRewardUor, p.RewardMultiplier, p.AnnualMintCap, p.MinValidatorSelfBondUor, p.PublicDelegationThresholdUor, p.CommissionMin, p.CommissionMax, p.CommissionDefault, p.CommissionUpdateSeconds, p.CommissionMaxChange, p.UnbondingSeconds, p.MaxValidators, p.Paused, state.ParameterVersion)
	}
	return nil, fmt.Errorf("ORIGIN_INVALID_ARGUMENT: unknown admin query")
}

// ABI 解码已固定每个字段的类型及数量。地址只由调用者与 20 字节地址参数转换，
// 不信任浏览器声明的管理员身份；经济参数保留链上精确字符串和单独控制的暂停位。
func (b adminBridge) write(ctx sdk.Context, signer, name string, a []any) error {
	switch name {
	case "updateRegistryParams":
		p := rt.Params{
			MaxAgentNameLength:       a[0].(uint64),
			MaxAgentSummaryLength:    a[1].(uint64),
			MaxWorkflowNameLength:    a[2].(uint64),
			MaxWorkflowSummaryLength: a[3].(uint64),
			MaxAgentTypeLength:       a[4].(uint64),
			MaxCoverUriLength:        a[5].(uint64),
			MaxMetadataUriLength:     a[6].(uint64),
		}
		return adminResponse(rk.NewMsgServerImpl(b.registry).UpdateParams(ctx, &rt.MsgUpdateParams{Authority: signer, Params: p}))
	case "updateRunParams":
		op, err := b.evmAddressToBech32(a[3].(common.Address))
		if err != nil {
			return err
		}
		p := ut.Params{
			MaxInputUriLength:  a[0].(uint64),
			MaxResultUriLength: a[1].(uint64),
			RunTimeoutSeconds:  a[2].(uint64),
			DefaultRunOperator: op,
		}
		return adminResponse(uk.NewMsgServerImpl(b.run).UpdateParams(ctx, &ut.MsgUpdateParams{Authority: signer, Params: p}))
	case "updateResourceParams":
		op, err := b.evmAddressToBech32(a[2].(common.Address))
		if err != nil {
			return err
		}
		p := st.Params{
			MaxResourceNameLength:    a[0].(uint64),
			MaxRegionLength:          a[1].(uint64),
			DefaultResourceOperator:  op,
			ActivationTimeoutSeconds: a[3].(uint64),
			MaxMonthPeriodCount:      a[4].(uint32),
			MaxYearPeriodCount:       a[5].(uint32),
		}
		return adminResponse(sk.NewMsgServerImpl(b.resource).UpdateParams(ctx, &st.MsgUpdateParams{Authority: signer, Params: p}))
	case "updateTokenomicsParams":
		current, err := b.token.Params.Get(ctx)
		if err != nil {
			return err
		}
		p := tt.Params{
			MintDenom: current.MintDenom, Paused: current.Paused,
			RewardEpochSeconds:           a[0].(uint64),
			StakeUnitUor:                 a[1].(string),
			BaseEpochRewardUor:           a[2].(string),
			RewardMultiplier:             a[3].(string),
			AnnualMintCap:                a[4].(string),
			MinValidatorSelfBondUor:      a[5].(string),
			PublicDelegationThresholdUor: a[6].(string),
			CommissionMin:                a[7].(string),
			CommissionMax:                a[8].(string),
			CommissionDefault:            a[9].(string),
			CommissionUpdateSeconds:      a[10].(uint64),
			CommissionMaxChange:          a[11].(string),
			UnbondingSeconds:             a[12].(uint64),
			MaxValidators:                a[13].(uint32),
		}
		return adminResponse(tk.NewMsgServerImpl(b.token).UpdateParams(ctx, &tt.MsgUpdateParams{Authority: signer, Params: p}))

	case "setRewardPaused":
		return adminResponse(tk.NewMsgServerImpl(b.token).SetRewardPaused(ctx, &tt.MsgSetRewardPaused{Authority: signer, Paused: a[0].(bool)}))
	case "proposeAdmin":
		candidate, err := b.evmAddressToBech32(a[0].(common.Address))
		if err != nil {
			return err
		}
		return adminResponse(tk.NewMsgServerImpl(b.token).ProposeAdmin(ctx, &tt.MsgProposeAdmin{Authority: signer, PendingAdmin: candidate}))
	case "acceptAdmin":
		return adminResponse(tk.NewMsgServerImpl(b.token).AcceptAdmin(ctx, &tt.MsgAcceptAdmin{PendingAdmin: signer}))
	}
	return fmt.Errorf("ORIGIN_INVALID_ARGUMENT: unknown admin operation")
}

// 防止空响应被当作成功交易并产生误导性的日志。
func adminResponse[T any](response *T, err error) error {
	if err != nil {
		return err
	}
	return requireNativeMsgResponse(response, "admin")
}
