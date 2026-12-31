package keeper_test

import (
	"bytes"
	"cosmossdk.io/collections"
	"fmt"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"testing"

	"github.com/stretchr/testify/require"

	"orchain/x/registry/keeper"
	"orchain/x/registry/types"
)

func TestMsgUpdateParams(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	params := types.DefaultParams()
	require.NoError(t, f.keeper.Params.Set(f.ctx, params))

	authorityStr, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
	require.NoError(t, err)

	// 使用默认参数
	testCases := []struct {
		name      string
		input     *types.MsgUpdateParams
		expErr    bool
		expErrMsg string
	}{
		{
			name: "nil message",
			// UpdateParams 也要和业务 Msg 一样防御 nil 请求，避免直接解引用 req.Authority 触发 panic。
			input:     nil,
			expErr:    true,
			expErrMsg: "message cannot be nil",
		},
		{
			name: "invalid authority",
			input: &types.MsgUpdateParams{
				Authority: "invalid",
				Params:    params,
			},
			expErr:    true,
			expErrMsg: "invalid authority",
		},
		{
			name: "invalid empty params",
			input: &types.MsgUpdateParams{
				Authority: authorityStr,
				Params:    types.Params{},
			},
			expErr: true,
		},
		{
			name: "all good",
			input: &types.MsgUpdateParams{
				Authority: authorityStr,
				Params:    params,
			},
			expErr: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ms.UpdateParams(f.ctx, tc.input)

			if tc.expErr {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.expErrMsg)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestMsgUpdateParamsRejectsInvalidParamsAsInvalidRequestWithoutWriting(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	initialParams := types.DefaultParams()
	require.NoError(t, f.keeper.Params.Set(f.ctx, initialParams))

	authorityStr, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
	require.NoError(t, err)

	_, err = ms.UpdateParams(f.ctx, &types.MsgUpdateParams{
		Authority: authorityStr,
		// 长度上限为 0 会让后续 Agent/Workflow 创建全部异常，必须被治理入口拦截并保持旧参数。
		Params: types.Params{},
	})
	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err), "invalid params should use module invalid request error: %v", err)

	storedParams, err := f.keeper.Params.Get(f.ctx)
	require.NoError(t, err)
	require.Equal(t, initialParams, storedParams)
}

func TestMsgUpdateParamsRejectsMalformedAuthorityAsInvalidRequest(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	_, err := ms.UpdateParams(f.ctx, &types.MsgUpdateParams{
		// authority 不是合法链地址时属于请求格式错误，不能丢失 registry 模块错误码。
		Authority: "invalid",
		Params:    types.DefaultParams(),
	})
	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err), "malformed authority should use module invalid request error: %v", err)
}

func TestMsgUpdateParamsRejectsZeroAuthorityAsInvalidRequest(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	// 全零 20 字节虽然能编码成合法 Bech32 文本，但不存在可控制它的私钥，不能作为治理签名人。
	zeroAuthority, err := f.addressCodec.BytesToString(bytes.Repeat([]byte{0}, 20))
	require.NoError(t, err)

	_, err = ms.UpdateParams(f.ctx, &types.MsgUpdateParams{
		Authority: zeroAuthority,
		Params:    types.DefaultParams(),
	})
	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err), "zero authority should use module invalid request error: %v", err)
	require.Contains(t, err.Error(), "address must not be zero")
}

// TestMsgUpdateParamsRejectsIncompatibleShrink 覆盖七个可调文本上限；
// 合法的参数不能把原本可查询、可更新、可导出的目录变成坏状态。
func TestMsgUpdateParamsRejectsIncompatibleShrink(t *testing.T) {
	cases := []struct {
		name   string
		shrink func(*types.Params)
	}{
		{"agent name", func(p *types.Params) { p.MaxAgentNameLength = 1 }},
		{"agent summary", func(p *types.Params) { p.MaxAgentSummaryLength = 1 }},
		{"workflow name", func(p *types.Params) { p.MaxWorkflowNameLength = 1 }},
		{"workflow summary", func(p *types.Params) { p.MaxWorkflowSummaryLength = 1 }},
		{"agent_type", func(p *types.Params) { p.MaxAgentTypeLength = 1 }},
		{"cover_uri", func(p *types.Params) { p.MaxCoverUriLength = 1 }},
		{"metadata_uri", func(p *types.Params) { p.MaxMetadataUriLength = 1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := initFixture(t)
			ms := keeper.NewMsgServerImpl(f.keeper)
			qs := keeper.NewQueryServerImpl(f.keeper)
			owner := testAddress(t, 1)
			agent, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
				Creator: owner, Name: "Original Agent", Summary: "agent summary", AgentType: "text", CoverUri: "ipfs://cover",
				MetadataUri: "ipfs://agent", BillingMode: types.AgentBillingModeFixed, PriceUor: testUOR(25),
			})
			require.NoError(t, err)
			workflow, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{
				Creator: owner, Name: "Original Workflow", Summary: "workflow summary", MetadataUri: "ipfs://workflow", StepCount: 1, PriceUor: testUOR(10),
			})
			require.NoError(t, err)
			before := types.DefaultParams()
			next := before
			tc.shrink(&next)
			authority, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
			require.NoError(t, err)
			_, err = ms.UpdateParams(f.ctx, &types.MsgUpdateParams{Authority: authority, Params: next})
			require.Error(t, err, "必须拒绝使存量记录失效的缩紧")
			require.ErrorIs(t, err, types.ErrInvalidRequest)
			require.Contains(t, err.Error(), tc.name)
			require.Contains(t, err.Error(), "1", "错误应定位到具体记录编号")
			stored, err := f.keeper.Params.Get(f.ctx)
			require.NoError(t, err)
			require.Equal(t, before, stored)
			_, err = qs.Agent(f.ctx, &types.QueryAgentRequest{AgentId: agent.AgentId})
			require.NoError(t, err)
			_, err = qs.Workflow(f.ctx, &types.QueryWorkflowRequest{WorkflowId: workflow.WorkflowId})
			require.NoError(t, err)
			_, err = qs.Agents(f.ctx, &types.QueryAgentsRequest{})
			require.NoError(t, err)
			_, err = qs.Workflows(f.ctx, &types.QueryWorkflowsRequest{})
			require.NoError(t, err)
			// 拒绝的是参数更新，目录所有者仍可按旧规则缩短名称，随后再尝试更严格的限制。
			_, err = ms.UpdateAgent(f.ctx, &types.MsgUpdateAgent{Creator: owner, AgentId: agent.AgentId, Name: "A", Status: types.RegistryStatusActive, BillingMode: types.AgentBillingModeFixed, PriceUor: testUOR(25)})
			require.NoError(t, err)
			_, err = ms.UpdateWorkflow(f.ctx, &types.MsgUpdateWorkflow{Creator: owner, WorkflowId: workflow.WorkflowId, Name: "W", Status: types.RegistryStatusActive, StepCount: 1, PriceUor: testUOR(10)})
			require.NoError(t, err)
			_, err = f.keeper.ExportGenesis(f.ctx)
			require.NoError(t, err)
		})
	}
}

// TestMsgUpdateParamsAllowsSafeShrink 验证保护逻辑不会一律禁止收紧，
// 空目录和实际字段均满足新限制的目录都应允许更新。
func TestMsgUpdateParamsAllowsSafeShrink(t *testing.T) {
	for _, populated := range []bool{false, true} {
		t.Run(fmt.Sprint(populated), func(t *testing.T) {
			f := initFixture(t)
			ms := keeper.NewMsgServerImpl(f.keeper)
			if populated {
				_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{Creator: testAddress(t, 1), Name: "A", AgentType: "t", BillingMode: types.AgentBillingModeFixed, PriceUor: testUOR(25)})
				require.NoError(t, err)
				_, err = ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{Creator: testAddress(t, 1), Name: "W", StepCount: 1, PriceUor: testUOR(10)})
				require.NoError(t, err)
			}
			params := types.NewParams(1, 1, 1, 1, 1, 1, 1)
			authority, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
			require.NoError(t, err)
			_, err = ms.UpdateParams(f.ctx, &types.MsgUpdateParams{Authority: authority, Params: params})
			require.NoError(t, err)
			stored, err := f.keeper.Params.Get(f.ctx)
			require.NoError(t, err)
			require.Equal(t, params, stored)
			_, err = f.keeper.ExportGenesis(f.ctx)
			require.NoError(t, err)
		})
	}
}

// TestMsgUpdateParamsChecksWorkflowMetadata 捕获只检查 Agent、遗漏共享 metadata 上限的 Workflow 路径。
func TestMsgUpdateParamsChecksWorkflowMetadata(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	_, err := ms.RegisterWorkflow(f.ctx, &types.MsgRegisterWorkflow{Creator: testAddress(t, 1), Name: "W", MetadataUri: "ipfs://workflow", StepCount: 1, PriceUor: testUOR(10)})
	require.NoError(t, err)
	params := types.DefaultParams()
	params.MaxMetadataUriLength = 1
	authority, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
	require.NoError(t, err)
	_, err = ms.UpdateParams(f.ctx, &types.MsgUpdateParams{Authority: authority, Params: params})
	require.ErrorContains(t, err, "workflow 1")
	require.ErrorContains(t, err, "metadata_uri")
}

// TestMsgUpdateParamsDecodeFailureKeepsParams 验证目录读取失败时不能先保存参数；
// 同时用坏记录证明放宽上限不扫描目录，也不会被无关旧数据阻断。
func TestMsgUpdateParamsDecodeFailureKeepsParams(t *testing.T) {
	for _, workflow := range []bool{false, true} {
		t.Run(fmt.Sprint(workflow), func(t *testing.T) {
			f := initFixture(t)
			ms := keeper.NewMsgServerImpl(f.keeper)
			prefix := types.AgentsKey
			if workflow {
				prefix = types.WorkflowsKey
			}
			rawKey, err := collections.EncodeKeyWithPrefix(prefix, f.keeper.Agents.KeyCodec(), uint64(1))
			require.NoError(t, err)
			sdk.UnwrapSDKContext(f.ctx).KVStore(f.storeKey).Set(rawKey, []byte{0xff})
			before := types.DefaultParams()
			next := before
			// metadata 是两个目录共享的限制，保证两条遍历分支都会执行。
			next.MaxMetadataUriLength = 1
			authority, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
			require.NoError(t, err)
			_, err = ms.UpdateParams(f.ctx, &types.MsgUpdateParams{Authority: authority, Params: next})
			require.Error(t, err)
			stored, err := f.keeper.Params.Get(f.ctx)
			require.NoError(t, err)
			require.Equal(t, before, stored)
			next = before
			next.MaxMetadataUriLength++
			_, err = ms.UpdateParams(f.ctx, &types.MsgUpdateParams{Authority: authority, Params: next})
			require.NoError(t, err)
			stored, err = f.keeper.Params.Get(f.ctx)
			require.NoError(t, err)
			require.Equal(t, next, stored)
		})
	}
}

// TestMsgUpdateParamsOutOfGasKeepsParams 在安全但需要遍历的收紧操作中耗尽 Gas，
// 捕获先写参数再检查存量的错误；失败后必须仍能按原规则读取目录和导出。
func TestMsgUpdateParamsOutOfGasKeepsParams(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	for i := 0; i < 20; i++ {
		_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{Creator: testAddress(t, 1), Name: "A", AgentType: "text", BillingMode: types.AgentBillingModeFixed, PriceUor: testUOR(25)})
		require.NoError(t, err)
	}
	authority, err := f.addressCodec.BytesToString(f.keeper.GetAuthority())
	require.NoError(t, err)
	before := types.DefaultParams()
	// 先测量普通更新所需 Gas，确保下一次的预算足够读写 Params，而不足以遍历全部目录。
	meter := storetypes.NewInfiniteGasMeter()
	measureCtx := sdk.UnwrapSDKContext(f.ctx).WithGasMeter(meter)
	_, err = ms.UpdateParams(measureCtx, &types.MsgUpdateParams{Authority: authority, Params: before})
	require.NoError(t, err)
	limitedCtx := sdk.UnwrapSDKContext(f.ctx).WithGasMeter(storetypes.NewGasMeter(meter.GasConsumed() + 100))
	next := before
	next.MaxAgentNameLength = 32
	require.Panics(t, func() { _, _ = ms.UpdateParams(limitedCtx, &types.MsgUpdateParams{Authority: authority, Params: next}) })
	stored, err := f.keeper.Params.Get(f.ctx)
	require.NoError(t, err)
	require.Equal(t, before, stored)
	_, err = keeper.NewQueryServerImpl(f.keeper).Agents(f.ctx, &types.QueryAgentsRequest{})
	require.NoError(t, err)
	_, err = f.keeper.ExportGenesis(f.ctx)
	require.NoError(t, err)
}
