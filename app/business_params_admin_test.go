package app

import (
	"context"
	"github.com/cosmos/cosmos-sdk/client/tx"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	signing "github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/stretchr/testify/require"

	tokenomicskeeper "orchain/x/ortokenomics/keeper"
	tokenomicstypes "orchain/x/ortokenomics/types"
	registrykeeper "orchain/x/registry/keeper"
	registrytypes "orchain/x/registry/types"
	resourcekeeper "orchain/x/resource/keeper"
	resourcetypes "orchain/x/resource/types"
	runkeeper "orchain/x/run/keeper"
	runtypes "orchain/x/run/types"
)

// TestBusinessParamsFollowCurrentAdmin 使用真实应用装配和 Admin 交接消息，
// 捕获业务模块仍绑定 gov、提前授予候选人权限或交接后残留旧 Admin 权限的问题。
func TestBusinessParamsFollowCurrentAdmin(t *testing.T) {
	for _, module := range []string{"registry", "run", "resource"} {
		t.Run(module, func(t *testing.T) {
			chain, ctx := gasFeeTestContext(t)
			admin, candidate, stranger := appAnteTestAddress(t, 61), appAnteTestAddress(t, 62), appAnteTestAddress(t, 63)
			require.NoError(t, chain.OrtokenomicsKeeper.Admin.Set(ctx, admin))
			require.NoError(t, chain.OrtokenomicsKeeper.PendingAdmin.Set(ctx, ""))
			update := businessParamsUpdateForTest(t, chain, ctx, module)
			// 使用大写 Bech32 也必须按同一账户授权，不能受文本大小写影响。
			require.NoError(t, update(ctx, strings.ToUpper(admin)))
			require.Error(t, update(ctx, stranger))
			require.Error(t, update(ctx, authtypes.NewModuleAddress("gov").String()))
			server := tokenomicskeeper.NewMsgServerImpl(chain.OrtokenomicsKeeper)
			_, err := server.ProposeAdmin(ctx, &tokenomicstypes.MsgProposeAdmin{Authority: admin, PendingAdmin: candidate})
			require.NoError(t, err)
			require.Error(t, update(ctx, candidate), "提名不应立即转移权限")
			require.NoError(t, update(ctx, admin))
			_, err = server.AcceptAdmin(ctx, &tokenomicstypes.MsgAcceptAdmin{PendingAdmin: candidate})
			require.NoError(t, err)
			require.Error(t, update(ctx, admin), "旧 Admin 不应保留管理权限")
			require.NoError(t, update(ctx, candidate))
			// 权限状态缺失时必须拒绝，不能降级接受源码中的旧 authority。
			require.NoError(t, chain.OrtokenomicsKeeper.Admin.Remove(ctx))
			require.Error(t, update(ctx, candidate))
		})
	}
}

// businessParamsUpdateForTest 为三个真实 MsgServer 准备合法参数，
// 每次改变一个参数并核对落库；越权请求失败时必须保留调用前状态。
func businessParamsUpdateForTest(t *testing.T, chain *App, ctx sdk.Context, module string) func(context.Context, string) error {
	t.Helper()
	switch module {
	case "registry":
		require.NoError(t, chain.RegistryKeeper.Params.Set(ctx, registrytypes.DefaultParams()))
		return func(ctx context.Context, authority string) error {
			before, err := chain.RegistryKeeper.Params.Get(ctx)
			require.NoError(t, err)
			next := before
			next.MaxAgentNameLength++
			_, err = registrykeeper.NewMsgServerImpl(chain.RegistryKeeper).UpdateParams(ctx, &registrytypes.MsgUpdateParams{Authority: authority, Params: next})
			after, readErr := chain.RegistryKeeper.Params.Get(ctx)
			require.NoError(t, readErr)
			if err != nil {
				require.Equal(t, before, after)
			} else {
				require.Equal(t, next, after)
			}
			return err
		}
	case "run":
		params := runtypes.DefaultParams()
		params.DefaultRunOperator = appAnteTestRunOperator(t)
		require.NoError(t, chain.RunKeeper.Params.Set(ctx, params))
		return func(ctx context.Context, authority string) error {
			before, err := chain.RunKeeper.Params.Get(ctx)
			require.NoError(t, err)
			next := before
			next.DefaultRunOperator = appAnteTestAddress(t, 64)
			// 每次合法调用都实际轮换，避免交接后的用例仅靠参数原值不变而假通过。
			if before.DefaultRunOperator == next.DefaultRunOperator {
				next.DefaultRunOperator = appAnteTestAddress(t, 69)
			}
			_, err = runkeeper.NewMsgServerImpl(chain.RunKeeper).UpdateParams(ctx, &runtypes.MsgUpdateParams{Authority: authority, Params: next})
			after, readErr := chain.RunKeeper.Params.Get(ctx)
			require.NoError(t, readErr)
			if err != nil {
				require.Equal(t, before, after)
			} else {
				require.Equal(t, next, after)
			}
			return err
		}
	default:
		params := resourcetypes.DefaultParams()
		params.DefaultResourceOperator = appAnteTestResourceOperator(t)
		require.NoError(t, chain.ResourceKeeper.Params.Set(ctx, params))
		return func(ctx context.Context, authority string) error {
			before, err := chain.ResourceKeeper.Params.Get(ctx)
			require.NoError(t, err)
			next := before
			next.DefaultResourceOperator = appAnteTestAddress(t, 65)
			// 新 Admin 获权后也必须真正写入另一个 Operator，而非只返回成功。
			if before.DefaultResourceOperator == next.DefaultResourceOperator {
				next.DefaultResourceOperator = appAnteTestAddress(t, 70)
			}
			_, err = resourcekeeper.NewMsgServerImpl(chain.ResourceKeeper).UpdateParams(ctx, &resourcetypes.MsgUpdateParams{Authority: authority, Params: next})
			after, readErr := chain.ResourceKeeper.Params.Get(ctx)
			require.NoError(t, readErr)
			if err != nil {
				require.Equal(t, before, after)
			} else {
				require.Equal(t, next, after)
			}
			return err
		}
	}
}

// TestBusinessParamsAdminExecutorSignedTransaction 验证真实签名、序列号、手续费和生产 Ante，
// Admin 兼任执行器时只能获得明确管理消息权限，不能借此转账或携带其他用户消息。
func TestBusinessParamsAdminExecutorSignedTransaction(t *testing.T) {
	chain, ctx := gasFeeTestContext(t)
	require.NoError(t, chain.AuthKeeper.Params.Set(ctx, authtypes.DefaultParams()))
	key := secp256k1.GenPrivKey()
	admin := sdk.AccAddress(key.PubKey().Address()).String()
	account := chain.AuthKeeper.NewAccountWithAddress(ctx, sdk.AccAddress(key.PubKey().Address()))
	require.NoError(t, account.SetPubKey(key.PubKey()))
	chain.AuthKeeper.SetAccount(ctx, account)
	require.NoError(t, chain.OrtokenomicsKeeper.Admin.Set(ctx, admin))
	require.NoError(t, chain.OrtokenomicsKeeper.PendingAdmin.Set(ctx, ""))
	params := runtypes.DefaultParams()
	params.DefaultRunOperator = admin
	require.NoError(t, chain.RunKeeper.Params.Set(ctx, params))
	resourceParams := resourcetypes.DefaultParams()
	resourceParams.DefaultResourceOperator = appAnteTestResourceOperator(t)
	require.NoError(t, chain.ResourceKeeper.Params.Set(ctx, resourceParams))
	require.NoError(t, chain.RegistryKeeper.Params.Set(ctx, registrytypes.DefaultParams()))
	coins := sdk.NewCoins(sdk.NewInt64Coin("uor", 1_000_000_000_000_000_000))
	require.NoError(t, chain.BankKeeper.MintCoins(ctx, tokenomicstypes.ModuleName, coins))
	require.NoError(t, chain.BankKeeper.SendCoinsFromModuleToAccount(ctx, tokenomicstypes.ModuleName, account.GetAddress(), coins))

	registryMessage := &registrytypes.MsgUpdateParams{Authority: admin, Params: registrytypes.DefaultParams()}
	transfer := &banktypes.MsgSend{FromAddress: admin, ToAddress: appAnteTestAddress(t, 66), Amount: sdk.NewCoins(sdk.NewInt64Coin("uor", 1))}
	exec := authz.NewMsgExec(sdk.AccAddress(key.PubKey().Address()), []sdk.Msg{registryMessage})
	cases := []struct {
		name     string
		messages []sdk.Msg
		prepare  func(sdk.Context)
		allowed  bool
	}{
		{name: "Registry直签", messages: []sdk.Msg{registryMessage}, allowed: true},
		{name: "Run直签", messages: []sdk.Msg{&runtypes.MsgUpdateParams{Authority: admin, Params: params}}, allowed: true},
		{name: "Resource直签", messages: []sdk.Msg{&resourcetypes.MsgUpdateParams{Authority: admin, Params: resourceParams}}, allowed: true},
		{name: "Admin可提名接任者", messages: []sdk.Msg{&tokenomicstypes.MsgProposeAdmin{Authority: admin, PendingAdmin: appAnteTestAddress(t, 67)}}, allowed: true},
		{name: "候选Operator可接受交接", messages: []sdk.Msg{&tokenomicstypes.MsgAcceptAdmin{PendingAdmin: admin}}, prepare: func(ctx sdk.Context) {
			require.NoError(t, chain.OrtokenomicsKeeper.Admin.Set(ctx, appAnteTestAddress(t, 68)))
			require.NoError(t, chain.OrtokenomicsKeeper.PendingAdmin.Set(ctx, admin))
		}, allowed: true},
		{name: "候选人未接受不能管理", messages: []sdk.Msg{registryMessage}, prepare: func(ctx sdk.Context) {
			require.NoError(t, chain.OrtokenomicsKeeper.Admin.Set(ctx, appAnteTestAddress(t, 68)))
			require.NoError(t, chain.OrtokenomicsKeeper.PendingAdmin.Set(ctx, admin))
		}},
		{name: "旧Admin立即失权", messages: []sdk.Msg{registryMessage}, prepare: func(ctx sdk.Context) {
			require.NoError(t, chain.OrtokenomicsKeeper.Admin.Set(ctx, appAnteTestAddress(t, 68)))
		}},
		{name: "未获提名不可接受交接", messages: []sdk.Msg{&tokenomicstypes.MsgAcceptAdmin{PendingAdmin: admin}}},
		{name: "管理身份缺失不能放行", messages: []sdk.Msg{registryMessage}, prepare: func(ctx sdk.Context) {
			require.NoError(t, chain.OrtokenomicsKeeper.Admin.Remove(ctx))
		}},
		{name: "仍拒绝转账", messages: []sdk.Msg{transfer}},
		{name: "混合管理与转账仍拒绝", messages: []sdk.Msg{registryMessage, transfer}},
		{name: "仍拒绝authz代执行", messages: []sdk.Msg{&exec}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// 每个案例使用同一初始账户的独立缓存，真实 Ante 扣费和序列递增不会污染后续案例。
			branch, _ := ctx.CacheContext()
			if tc.prepare != nil {
				tc.prepare(branch)
			}
			signed := signedBusinessParamsTx(t, chain, branch, key, account.GetAccountNumber(), tc.messages...)
			raw, err := chain.TxConfig().TxEncoder()(signed)
			require.NoError(t, err)
			decoded, err := chain.TxConfig().TxDecoder()(raw)
			require.NoError(t, err)
			anteCtx, err := chain.AnteHandler()(branch.WithTxBytes(raw), decoded, false)
			if !tc.allowed {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			// 通过生产消息路由执行，证明真实签名经过完整 Ante 后能够写入对应模块。
			for _, message := range tc.messages {
				handler := chain.MsgServiceRouter().Handler(message)
				require.NotNil(t, handler)
				_, err = handler(anteCtx, message)
				require.NoError(t, err)
			}
		})
	}

}

// signedBusinessParamsTx 只在内存中生成公开测试账户交易，覆盖真实 protobuf signer 提取和直接签名路径。
func signedBusinessParamsTx(t *testing.T, chain *App, ctx sdk.Context, key cryptotypes.PrivKey, accountNumber uint64, messages ...sdk.Msg) sdk.Tx {
	t.Helper()
	builder := chain.TxConfig().NewTxBuilder()
	require.NoError(t, builder.SetMsgs(messages...))
	builder.SetGasLimit(500_000)
	builder.SetFeeAmount(sdk.NewCoins(sdk.NewInt64Coin("uor", 500_000_000_000_000)))
	require.NoError(t, builder.SetSignatures(signing.SignatureV2{PubKey: key.PubKey(), Data: &signing.SingleSignatureData{SignMode: signing.SignMode_SIGN_MODE_DIRECT}, Sequence: 0}))
	signature, err := tx.SignWithPrivKey(context.Background(), signing.SignMode_SIGN_MODE_DIRECT, authsigning.SignerData{ChainID: ctx.ChainID(), AccountNumber: accountNumber, Sequence: 0}, builder, key, chain.TxConfig(), 0)
	require.NoError(t, err)
	require.NoError(t, builder.SetSignatures(signature))
	return builder.GetTx()
}

// TestBusinessParamsUpgradePreservesState 防止权限规则改变却沿用旧模块版本，
// 同时证明从当前版本升级不会改写已有参数或 Admin 身份。
func TestBusinessParamsUpgradePreservesState(t *testing.T) {
	chain, ctx := gasFeeTestContext(t)
	admin := appAnteTestAddress(t, 71)
	require.NoError(t, chain.OrtokenomicsKeeper.Admin.Set(ctx, admin))
	runParams := runtypes.DefaultParams()
	runParams.DefaultRunOperator = appAnteTestRunOperator(t)
	resourceParams := resourcetypes.DefaultParams()
	resourceParams.DefaultResourceOperator = appAnteTestResourceOperator(t)
	registryParams := registrytypes.DefaultParams()
	registryParams.MaxAgentNameLength = 50
	require.NoError(t, chain.RegistryKeeper.Params.Set(ctx, registryParams))
	require.NoError(t, chain.RunKeeper.Params.Set(ctx, runParams))
	require.NoError(t, chain.ResourceKeeper.Params.Set(ctx, resourceParams))
	require.True(t, chain.UpgradeKeeper.HasHandler("business-params-admin-v1"))
	versions := chain.ModuleManager.GetVersionMap()
	versions[registrytypes.ModuleName], versions[runtypes.ModuleName], versions[resourcetypes.ModuleName] = 3, 5, 6
	upgraded, err := chain.runFullBugRemediationMigrations(ctx, versions)
	require.NoError(t, err)
	require.Equal(t, uint64(4), upgraded[registrytypes.ModuleName])
	require.Equal(t, uint64(6), upgraded[runtypes.ModuleName])
	require.Equal(t, uint64(7), upgraded[resourcetypes.ModuleName])
	afterRegistry, err := chain.RegistryKeeper.Params.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, registryParams, afterRegistry)
	afterRun, err := chain.RunKeeper.Params.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, runParams, afterRun)
	afterResource, err := chain.ResourceKeeper.Params.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, resourceParams, afterResource)
	afterAdmin, err := chain.OrtokenomicsKeeper.Admin.Get(ctx)
	require.NoError(t, err)
	require.Equal(t, admin, afterAdmin)
}
