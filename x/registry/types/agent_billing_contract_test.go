package types_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	registrytypes "orchain/x/registry/types"
)

func TestAgentBillingProtocolRemovesPerRunMaximumBudget(t *testing.T) {
	// 全局 Run 授权已经承担用户总消费上限，Registry 不得继续暴露任何单 Run 最大预算。
	// 反射契约同时覆盖目录记录和注册/更新消息，避免旧客户端从任一入口继续提交该字段。
	for _, message := range []any{
		registrytypes.Agent{},
		registrytypes.MsgRegisterAgent{},
		registrytypes.MsgUpdateAgent{},
	} {
		messageType := reflect.TypeOf(message)
		// 拆分旧字段名，既能锁定编译后的 Go 合约，又让仓库反向扫描只报告真实实现残留。
		legacyFieldName := "Max" + "Budget" + "Uor"
		_, found := messageType.FieldByName(legacyFieldName)
		require.Falsef(t, found, "%s must not expose the legacy per-Run budget field", messageType.Name())
	}
}
