package types_test

import (
	"reflect"
	"testing"

	"github.com/cosmos/gogoproto/proto"
	"github.com/stretchr/testify/require"

	runtypes "orchain/x/run/types"
)

func TestRunAuthorizationProtocolTypesExist(t *testing.T) {
	// 这些零值构造是协议层编译契约；只要 Proto 漏生成任意授权或用量消息，
	// 测试就会在 Keeper 实现之前失败，避免业务代码围绕一个不完整接口继续扩散。
	require.NotNil(t, &runtypes.RunSpendAuthorization{})
	require.NotNil(t, &runtypes.RunAuthorizationView{})
	require.NotNil(t, &runtypes.RunUsageCharge{})
	require.NotNil(t, &runtypes.MsgCreateRunAuthorization{})
	require.NotNil(t, &runtypes.MsgUpdateRunAuthorization{})
	require.NotNil(t, &runtypes.MsgRevokeRunAuthorization{})
	require.NotNil(t, &runtypes.MsgRecordRunUsage{})
}

func TestRunProtocolExposesPlatformRunCreationPermission(t *testing.T) {
	// 用户允许平台代建是消费授权本身的链上事实，字段必须同时出现在持久化授权和创建授权消息中；
	// 若只改前端开关或只改其中一个 Proto，节点重启、查询或新授权创建会丢失真实权限。
	for _, messageType := range []reflect.Type{
		reflect.TypeOf(runtypes.RunSpendAuthorization{}),
		reflect.TypeOf(runtypes.MsgCreateRunAuthorization{}),
	} {
		_, found := messageType.FieldByName("AllowPlatformRunCreation")
		require.Truef(t, found, "%s must expose AllowPlatformRunCreation", messageType.Name())
	}

	// 通过 protobuf 的真实类型注册表检查新增消息，确保 gRPC、交易解码和 InterfaceRegistry
	// 最终使用的是同一套生成协议，而不是测试里临时声明的替身类型。
	require.NotNil(t, proto.MessageType("orchain.run.v1.MsgSetPlatformRunCreation"))
	require.NotNil(t, proto.MessageType("orchain.run.v1.MsgCreateAgentRunFor"))
}

func TestRunProtocolRemovesEscrowFields(t *testing.T) {
	// 项目会重置开发链，因此旧托管字段必须从协议直接删除，
	// 不能保留废弃字段并在 Keeper 中静默忽略，否则前端或旧客户端仍会误以为存在单 Run 预算。
	assertNoProtoField(t, reflect.TypeOf(runtypes.MsgCreateAgentRun{}), "BudgetUor")
	assertNoProtoField(t, reflect.TypeOf(runtypes.MsgCompleteRunResult{}), "ActualCostUor")
	assertNoProtoField(t, reflect.TypeOf(runtypes.Run{}), "CostUor")
	assertNoProtoField(t, reflect.TypeOf(runtypes.Run{}), "ActualCostUor")
	assertNoProtoField(t, reflect.TypeOf(runtypes.Run{}), "SettledUor")
	assertNoProtoField(t, reflect.TypeOf(runtypes.Run{}), "RefundedUor")
}

func assertNoProtoField(t *testing.T, messageType reflect.Type, fieldName string) {
	t.Helper()
	_, found := messageType.FieldByName(fieldName)
	require.Falsef(t, found, "%s must not expose legacy field %s", messageType.Name(), fieldName)
}
