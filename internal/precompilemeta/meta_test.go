package precompilemeta

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
)

// 导出的 JSON 必须与运行时代码导出的 ABI、地址和事件完全一致，防止应用团队按过期接口签名。
func TestDeliveryMetadataMatchesChainSource(t *testing.T) {
	raw, err := os.ReadFile("../../docs/integration/precompiles.json")
	if err != nil {
		t.Fatal(err)
	}
	var delivered Response
	if err := json.Unmarshal(raw, &delivered); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(delivered, Metadata()) {
		t.Fatal("导出的 ABI 元数据已过期，请重新执行 scripts/export-precompile-metadata.go")
	}
}

func TestMetadata(t *testing.T) {
	meta := Metadata()

	if meta.ChainID.Cosmos != "origins-dev-2" {
		t.Fatalf("cosmos chain id = %q", meta.ChainID.Cosmos)
	}
	if meta.ChainID.EVM != 786002 {
		t.Fatalf("evm chain id = %d", meta.ChainID.EVM)
	}
	if meta.Denom.Base != "uor" || meta.Denom.Display != "orx" || meta.Denom.Decimals != 18 {
		t.Fatalf("denom = %#v", meta.Denom)
	}

	expected := map[string]string{
		// 管理 ABI 同样提供给钱包，不能只在页面内维护地址。
		"admin":    "0x0000000000000000000000000000000000000904",
		"registry": "0x0000000000000000000000000000000000000900",
		"run":      "0x0000000000000000000000000000000000000902",
		"resource": "0x0000000000000000000000000000000000000903",
	}
	for name, address := range expected {
		contract, ok := meta.Contracts[name]
		if !ok {
			t.Fatalf("missing contract %s", name)
		}
		if contract.Address != address {
			t.Fatalf("%s address = %s", name, contract.Address)
		}
		if len(contract.ABI) == 0 {
			t.Fatalf("%s ABI is empty", name)
		}
	}

	// 固定列表长度与独立 contains 测试组合，既防止协议错误码被静默删除，也允许明确新增稳定错误码。
	if len(meta.ErrorCodes) != 9 || !slices.Contains(meta.ErrorCodes, "ORIGIN_STALE_PARAMS") {
		t.Fatalf("error codes = %#v", meta.ErrorCodes)
	}
	if meta.AmountUnit.ORBaseDenom != "uor" || meta.AmountUnit.ORDecimals != 18 {
		t.Fatalf("amount unit = %#v", meta.AmountUnit)
	}
	// 前端必须从元数据得到唯一 OR 资产符号和 EIP-1559/快速最终性口径，不再依赖 CU 购买参数。
	if meta.NativeSymbol != "OR" || meta.FeeModel != "eip1559" || meta.Confirmations != 1 {
		t.Fatalf("network metadata = %#v", meta)
	}
}

func TestMetadataPublishesOnlyV5ResourceMethods(t *testing.T) {
	resourceABI := Metadata().Contracts["resource"].ABI
	methods := make(map[string]struct{})
	for _, rawEntry := range resourceABI {
		entry, ok := rawEntry.(map[string]any)
		if !ok || entry["type"] != "function" {
			continue
		}
		name, ok := entry["name"].(string)
		if ok {
			methods[name] = struct{}{}
		}
	}

	expected := []string{
		"registerResource",
		"updateResource",
		"createLease",
		"activateLease",
		"cancelLease",
		"terminateLease",
	}
	if len(methods) != len(expected) {
		t.Fatalf("Resource ABI methods = %#v", methods)
	}
	for _, method := range expected {
		if _, ok := methods[method]; !ok {
			t.Fatalf("Resource ABI 缺少 v5 方法 %s", method)
		}
	}
	// 元数据直接交给钱包构造交易，旧通用状态入口和按进度领取入口都不能继续发布给客户端；
	// v5 在激活时一次性向资源指定钱包付款，继续暴露 claim 会让调用方误判资金仍留在托管账户。
	if _, ok := methods["update"+"LeaseStatus"]; ok {
		t.Fatalf("Resource ABI 不应继续发布旧通用状态方法")
	}
	if _, ok := methods["claim"+"LeaseRevenue"]; ok {
		t.Fatalf("Resource ABI 不应继续发布旧领取收入方法")
	}
}

func TestMetadataPublishesDedicatedAlreadySettledErrorCode(t *testing.T) {
	// 协议将重复结算定义为独立稳定错误码；钱包和前端只有从元数据读取到它，
	// 才能把幂等重试提示与普通状态迁移错误区分开，而不是展示不可诊断的通用失败。
	codes := Metadata().ErrorCodes
	if !slices.Contains(codes, "ORIGIN_ALREADY_SETTLED") {
		t.Fatalf("precompile 元数据缺少 ORIGIN_ALREADY_SETTLED，实际错误码: %v", codes)
	}
}
