package types

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestRunJSONDoesNotExposeProgressPercent 固化对接方可见的最终协议，
// 防止生成代码再次把无法验证且不参与结算的进度字段写回 Run 或状态交易 JSON。
func TestRunJSONDoesNotExposeProgressPercent(t *testing.T) {
	tests := []struct {
		name    string
		message any
	}{
		{name: "run", message: &Run{}},
		{name: "status message", message: &MsgUpdateRunStatus{}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			// 反射只用于在旧生成代码存在字段时写入非零值，让 RED 阶段能够观察到真实 JSON 泄漏；
			// 字段删除后本测试仍通过同一公开序列化边界验证最终协议，而不依赖已删除的 Go 成员。
			value := reflect.ValueOf(test.message).Elem().FieldByName("ProgressPercent")
			if value.IsValid() {
				value.SetUint(66)
			}
			payload, err := json.Marshal(test.message)
			if err != nil {
				t.Fatalf("marshal protocol message: %v", err)
			}
			if strings.Contains(string(payload), "progress_percent") {
				t.Fatalf("protocol JSON must not expose progress_percent: %s", payload)
			}
		})
	}
}
