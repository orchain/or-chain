package keeper_test

import (
	"testing"
	"time"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"orchain/x/run/keeper"
	"orchain/x/run/types"
)

func TestRunAuthorizationByOwnerMapsMissingAuthorizationToGRPCNotFound(t *testing.T) {
	f := initFixture(t)
	queryServer := keeper.NewQueryServerImpl(f.keeper)

	// HTTP API 依赖 gRPC Gateway 把 codes.NotFound 转成 HTTP 404，前端才能把首次使用的钱包展示为“未授权”而不是网关故障。
	_, err := queryServer.RunAuthorizationByOwner(
		f.ctx,
		&types.QueryRunAuthorizationByOwnerRequest{Owner: testAddress(t, 1)},
	)
	require.Error(t, err)
	require.Equal(t, codes.NotFound, status.Code(err))
	require.ErrorContains(t, err, types.ErrAuthorizationNotFound.Error())
}

func TestAuthorizationStatusPriority(t *testing.T) {
	now := time.Unix(100, 0)
	base := types.RunSpendAuthorization{
		SpendLimitUor: testUOR(10),
		SpentUor:      testUOR(0),
		ExpiresAt:     200,
	}

	require.Equal(t, types.AuthorizationStatusActive, keeper.AuthorizationStatus(base, now))

	exhausted := base
	exhausted.SpentUor = testUOR(10)
	require.Equal(t, types.AuthorizationStatusExhausted, keeper.AuthorizationStatus(exhausted, now))

	expired := exhausted
	expired.ExpiresAt = 100
	// 到期优先于耗尽，前端必须解释为“授权已到期”，不能暗示增额即可恢复。
	require.Equal(t, types.AuthorizationStatusExpired, keeper.AuthorizationStatus(expired, now))

	revoked := expired
	revoked.RevokedAt = 99
	// 撤销是 owner 的永久动作，优先级最高，即使授权同时到期和耗尽也保持 revoked。
	require.Equal(t, types.AuthorizationStatusRevoked, keeper.AuthorizationStatus(revoked, now))
}

func TestCreateUpdateRevokeRunAuthorizationLifecycle(t *testing.T) {
	f := initFixture(t)
	msgServer := keeper.NewMsgServerImpl(f.keeper)
	owner := testAddress(t, 1)

	created, err := msgServer.CreateRunAuthorization(f.ctx, &types.MsgCreateRunAuthorization{
		Owner:         owner,
		SpendLimitUor: testUOR(100),
		ExpiresAt:     200,
	})
	require.NoError(t, err)
	require.Equal(t, uint64(1), created.AuthorizationId)

	authorization, err := f.keeper.GetCurrentAuthorization(f.ctx, owner)
	require.NoError(t, err)
	require.Equal(t, created.AuthorizationId, authorization.AuthorizationId)
	require.True(t, authorization.SpentUor.IsZero())
	require.Equal(t, 0, f.bank.sendCalls, "授权管理不得移动用户钱包资金")

	_, err = msgServer.CreateRunAuthorization(f.ctx, &types.MsgCreateRunAuthorization{
		Owner:         owner,
		SpendLimitUor: testUOR(200),
		ExpiresAt:     300,
	})
	require.ErrorIs(t, err, types.ErrAuthorizationConflict)

	// 模拟已经消费 80uor；更新不能抹掉累计消费，但 exhausted 可通过增额恢复 active。
	authorization.SpentUor = testUOR(80)
	authorization.SpendLimitUor = testUOR(80)
	require.NoError(t, f.keeper.Authorizations.Set(f.ctx, authorization.AuthorizationId, authorization))
	_, err = msgServer.UpdateRunAuthorization(f.ctx, &types.MsgUpdateRunAuthorization{
		Owner:           owner,
		AuthorizationId: authorization.AuthorizationId,
		SpendLimitUor:   testUOR(120),
		ExpiresAt:       250,
	})
	require.NoError(t, err)

	updated, err := f.keeper.GetAuthorization(f.ctx, authorization.AuthorizationId)
	require.NoError(t, err)
	require.True(t, updated.SpentUor.Equal(testUOR(80)))
	require.Equal(t, types.AuthorizationStatusActive, keeper.AuthorizationStatus(updated, time.Unix(100, 0)))

	_, err = msgServer.RevokeRunAuthorization(f.ctx, &types.MsgRevokeRunAuthorization{
		Owner:           owner,
		AuthorizationId: authorization.AuthorizationId,
	})
	require.NoError(t, err)
	revoked, err := f.keeper.GetAuthorization(f.ctx, authorization.AuthorizationId)
	require.NoError(t, err)
	require.Equal(t, int64(100), revoked.RevokedAt)
	require.Equal(t, 0, f.bank.sendCalls, "撤销授权不得调用 Bank 转账")

	next, err := msgServer.CreateRunAuthorization(f.ctx, &types.MsgCreateRunAuthorization{
		Owner:         owner,
		SpendLimitUor: testUOR(50),
		ExpiresAt:     220,
	})
	require.NoError(t, err)
	require.Equal(t, uint64(2), next.AuthorizationId)
}

func TestSetPlatformRunCreationChangesOnlyCurrentAuthorizationPermission(t *testing.T) {
	f := initFixture(t)
	msgServer := keeper.NewMsgServerImpl(f.keeper)
	owner := testAddress(t, 1)
	created, err := msgServer.CreateRunAuthorization(f.ctx, &types.MsgCreateRunAuthorization{
		Owner: owner, SpendLimitUor: testUOR(100), ExpiresAt: 200, AllowPlatformRunCreation: true,
	})
	require.NoError(t, err)

	stored, err := f.keeper.GetAuthorization(f.ctx, created.AuthorizationId)
	require.NoError(t, err)
	require.True(t, stored.AllowPlatformRunCreation, "创建授权时用户的一次签名必须保存平台代建选择")

	_, err = msgServer.SetPlatformRunCreation(f.ctx, &types.MsgSetPlatformRunCreation{
		Owner: owner, AuthorizationId: created.AuthorizationId, Allowed: false,
	})
	require.NoError(t, err)

	updated, err := f.keeper.GetAuthorization(f.ctx, created.AuthorizationId)
	require.NoError(t, err)
	require.False(t, updated.AllowPlatformRunCreation)
	require.True(t, updated.SpendLimitUor.Equal(testUOR(100)), "切换代建权限不能改写用户消费额度")
	require.Equal(t, int64(200), updated.ExpiresAt, "切换代建权限不能改写授权有效期")
	require.Zero(t, f.bank.sendCalls, "切换代建权限不得移动用户钱包资金")
}

func TestRunAuthorizationRejectsInvalidManagementRequests(t *testing.T) {
	f := initFixture(t)
	msgServer := keeper.NewMsgServerImpl(f.keeper)
	owner := testAddress(t, 1)
	other := testAddress(t, 2)

	for _, test := range []struct {
		name string
		msg  *types.MsgCreateRunAuthorization
	}{
		{name: "invalid owner", msg: &types.MsgCreateRunAuthorization{Owner: "invalid", SpendLimitUor: testUOR(1), ExpiresAt: 200}},
		{name: "zero limit", msg: &types.MsgCreateRunAuthorization{Owner: owner, SpendLimitUor: testUOR(0), ExpiresAt: 200}},
		{name: "wrong denom", msg: &types.MsgCreateRunAuthorization{Owner: owner, SpendLimitUor: sdk.NewInt64Coin("uatom", 1), ExpiresAt: 200}},
		{name: "past expiry", msg: &types.MsgCreateRunAuthorization{Owner: owner, SpendLimitUor: testUOR(1), ExpiresAt: 100}},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := msgServer.CreateRunAuthorization(f.ctx, test.msg)
			require.Error(t, err)
		})
	}

	created, err := msgServer.CreateRunAuthorization(f.ctx, &types.MsgCreateRunAuthorization{
		Owner: owner, SpendLimitUor: testUOR(10), ExpiresAt: 200,
	})
	require.NoError(t, err)
	authorization, err := f.keeper.GetAuthorization(f.ctx, created.AuthorizationId)
	require.NoError(t, err)
	authorization.SpentUor = testUOR(7)
	require.NoError(t, f.keeper.Authorizations.Set(f.ctx, created.AuthorizationId, authorization))

	_, err = msgServer.UpdateRunAuthorization(f.ctx, &types.MsgUpdateRunAuthorization{
		Owner: other, AuthorizationId: created.AuthorizationId, SpendLimitUor: testUOR(9), ExpiresAt: 210,
	})
	require.Error(t, err)
	_, err = msgServer.UpdateRunAuthorization(f.ctx, &types.MsgUpdateRunAuthorization{
		Owner: owner, AuthorizationId: created.AuthorizationId, SpendLimitUor: testUOR(6), ExpiresAt: 210,
	})
	require.ErrorContains(t, err, "spent_uor")
}

func TestRunAuthorizationQuerySeparatesStatusAndWalletUsable(t *testing.T) {
	f := initFixture(t)
	msgServer := keeper.NewMsgServerImpl(f.keeper)
	queryServer := keeper.NewQueryServerImpl(f.keeper)
	owner := testAddress(t, 1)
	setTestBalance(t, f, owner, 40)

	created, err := msgServer.CreateRunAuthorization(f.ctx, &types.MsgCreateRunAuthorization{
		Owner: owner, SpendLimitUor: testUOR(100), ExpiresAt: 200,
	})
	require.NoError(t, err)
	authorization, err := f.keeper.GetAuthorization(f.ctx, created.AuthorizationId)
	require.NoError(t, err)
	authorization.SpentUor = testUOR(20)
	require.NoError(t, f.keeper.Authorizations.Set(f.ctx, created.AuthorizationId, authorization))

	response, err := queryServer.RunAuthorizationByOwner(f.ctx, &types.QueryRunAuthorizationByOwnerRequest{Owner: owner})
	require.NoError(t, err)
	view := response.AuthorizationView
	require.Equal(t, types.AuthorizationStatusActive, view.Status)
	require.True(t, view.RemainingUor.Equal(testUOR(80)))
	require.True(t, view.WalletSpendableUor.Equal(testUOR(40)))
	require.True(t, view.UsableUor.Equal(testUOR(40)))
	require.True(t, view.IsCurrent)

	// 钱包不足只缩小 usable_uor；授权仍是 active，因为授权状态只由撤销、时间和累计额度决定。
	setTestBalance(t, f, owner, 0)
	historicalResponse, err := queryServer.RunAuthorizationByID(f.ctx, &types.QueryRunAuthorizationByIDRequest{
		AuthorizationId: created.AuthorizationId,
	})
	require.NoError(t, err)
	require.Equal(t, types.AuthorizationStatusActive, historicalResponse.AuthorizationView.Status)
	require.True(t, historicalResponse.AuthorizationView.UsableUor.IsZero())
}
