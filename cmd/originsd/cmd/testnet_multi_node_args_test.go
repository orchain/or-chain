package cmd

import (
	"os"
	"path/filepath"
	"testing"

	clienthelpers "cosmossdk.io/client/v2/helpers"
	svrcmd "github.com/cosmos/cosmos-sdk/server/cmd"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"
)

func multiNodeTestOperator(t *testing.T, seed byte) string {
	t.Helper()
	payload := make([]byte, 20)
	for index := range payload {
		payload[index] = seed
	}
	address, err := sdk.Bech32ifyAddressBytes("origins", payload)
	require.NoError(t, err)
	return address
}

func multiNodeRequiredOperatorArgs(t *testing.T) []string {
	t.Helper()
	return []string{
		"--run-operator", multiNodeTestOperator(t, 0x31),
		"--resource-operator", multiNodeTestOperator(t, 0x32),
		"--tokenomics-admin", multiNodeTestOperator(t, 0x33),
	}
}

func TestMultiNodeCommandExposesDedicatedTokenomicsAdminFlag(t *testing.T) {
	rootCmd := NewRootCmd()
	multiNodeCmd, _, err := rootCmd.Find([]string{"multi-node"})
	require.NoError(t, err)
	require.NotNil(t, multiNodeCmd)

	// Tokenomics Admin 拥有参数和升级权限，不能继续隐式复用 Run Operator。
	// 初始化命令必须要求部署者显式提供独立字段，具体地址在生成 Genesis 前填写。
	flag := multiNodeCmd.Flags().Lookup("tokenomics-admin")
	require.NotNil(t, flag, "multi-node must expose --tokenomics-admin")
	require.Empty(t, flag.DefValue, "tokenomics admin must not have a compiled-in default wallet")
}

func TestParseValidatorStakeAmountsReplicatesOnePositiveAmount(t *testing.T) {
	// 单个正整数是最安全、最常用的本地链配置，应明确复制给每个验证者，
	// 避免要求运维手工重复同一个 18 位 uor 数字而产生漏项。
	stakes, err := parseValidatorStakeAmounts("1000000000000000000", 3)
	if err != nil {
		t.Fatalf("解析单值质押失败: %v", err)
	}
	for index := 0; index < 3; index++ {
		coin, ok := stakes[index]
		if !ok || coin.Denom != "uor" || coin.Amount.String() != "1000000000000000000" {
			t.Fatalf("验证者 %d 的质押不正确: %#v", index, coin)
		}
	}
}

func TestParseValidatorStakeAmountsRejectsInvalidValuesWithoutPanic(t *testing.T) {
	// 零/负数会生成无投票权验证者或让 sdk.NewCoin panic；非法文本与数量不匹配也不能静默回退默认值。
	for _, input := range []string{"0", "-1", "not-a-number", "1,2"} {
		var parseErr error
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Fatalf("非法质押 %q 不应触发 panic: %v", input, recovered)
				}
			}()
			_, parseErr = parseValidatorStakeAmounts(input, 3)
		}()
		if parseErr == nil {
			t.Fatalf("非法质押配置 %q 必须返回错误", input)
		}
	}
}

func TestParseValidatorMinSelfDelegationsAndRequireStakeAtLeastMinimum(t *testing.T) {
	// 最低自委托和实际自质押是两个独立概念。最低值可以保持 1024 OR，
	// 实际初始质押可以更高，但任何一个验证者都不能低于自己的最低值。
	minimums, err := parseValidatorMinSelfDelegations("1024000000000000000000000", 2)
	if err != nil {
		t.Fatalf("解析最低自委托失败: %v", err)
	}
	stakes, err := parseValidatorStakeAmounts("2048000000000000000000000,1024000000000000000000000", 2)
	if err != nil {
		t.Fatalf("解析实际自质押失败: %v", err)
	}
	if err := validateValidatorStakeMinimums(stakes, minimums, 2); err != nil {
		t.Fatalf("不低于最低值的自质押不应失败: %v", err)
	}

	tooLow, err := parseValidatorStakeAmounts("1023999999999999999999", 2)
	if err != nil {
		t.Fatalf("正整数应先成功解析: %v", err)
	}
	if err := validateValidatorStakeMinimums(tooLow, minimums, 2); err == nil {
		t.Fatal("低于 1024 OR 最低自委托的实际质押必须失败")
	}
	if _, err := parseValidatorMinSelfDelegations("1023999999999999999999", 1); err == nil {
		t.Fatal("最低自委托配置本身低于项目 1024 OR 底线时必须失败")
	}
}

func TestParseValidatorAccountAmountsRequiresEnoughFundsForStake(t *testing.T) {
	// 验证者总创世余额与自质押是两个不同概念；固定供应链需要把大额储备留在验证者账户，
	// 同时只质押明确配置的 1024 OR 或更高金额，因此解析器必须保留完整大整数并验证余额足以覆盖对应质押。
	stakes, err := parseValidatorStakeAmounts("1000000000000000000", 1)
	if err != nil {
		t.Fatalf("解析质押失败: %v", err)
	}
	accounts, err := parseValidatorAccountAmounts("9989980000000000000000000", stakes, 1)
	if err != nil {
		t.Fatalf("解析验证者创世余额失败: %v", err)
	}
	if accounts[0].Denom != "uor" || accounts[0].Amount.String() != "9989980000000000000000000" {
		t.Fatalf("验证者创世余额不正确: %#v", accounts[0])
	}
	if _, err := parseValidatorAccountAmounts("999999999999999999", stakes, 1); err == nil {
		t.Fatal("创世余额低于质押时必须失败")
	}
}

func TestParseValidatorAccountAmountsRejectsInvalidValuesWithoutPanic(t *testing.T) {
	// 固定总供应金额不能经过 float64；零、负数、非法文本和列表缺项必须在创建任何私钥前失败。
	stakes, err := parseValidatorStakeAmounts("1", 2)
	if err != nil {
		t.Fatalf("解析测试质押失败: %v", err)
	}
	for _, input := range []string{"0", "-1", "not-a-number", "1,2,3"} {
		var parseErr error
		func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Fatalf("非法验证者余额 %q 不应触发 panic: %v", input, recovered)
				}
			}()
			_, parseErr = parseValidatorAccountAmounts(input, stakes, 2)
		}()
		if parseErr == nil {
			t.Fatalf("非法验证者余额 %q 必须返回错误", input)
		}
	}
}

func TestParseValidatorPortsRequiresCompleteUniqueValidList(t *testing.T) {
	// 每个验证者必须有一个有效且不重复的 RPC 端口；缺项当前会写出空监听地址，重复项则导致节点启动冲突。
	for _, input := range []string{"26657", "26657,26657", "26657,not-a-port", "26657,70000", "26656,26654"} {
		if _, err := parseValidatorPorts(input, 2); err == nil {
			t.Fatalf("非法端口配置 %q 必须返回错误", input)
		}
	}
	ports, err := parseValidatorPorts("26657,26654", 2)
	if err != nil {
		t.Fatalf("合法端口列表不应失败: %v", err)
	}
	if ports[0] != "26657" || ports[1] != "26654" {
		t.Fatalf("端口映射不正确: %#v", ports)
	}
}

func TestValidateMultiNodeDestinationRejectsTraversalAndExistingNode(t *testing.T) {
	// node-dir-prefix 会参与 filepath.Join；必须拒绝路径穿越，并在目标目录已存在时停止，
	// 防止覆盖旧验证人私钥或在失败回滚时删除原有节点。
	outputDir := t.TempDir()
	if err := validateMultiNodeDestination(outputDir, "../escape", 1); err == nil {
		t.Fatal("包含路径穿越的 node-dir-prefix 必须被拒绝")
	}
	if err := os.Mkdir(filepath.Join(outputDir, "validator0"), 0o700); err != nil {
		t.Fatalf("创建已有验证者目录失败: %v", err)
	}
	if err := validateMultiNodeDestination(outputDir, "validator", 1); err == nil {
		t.Fatal("已有 validator0 时必须拒绝覆盖")
	}
	if err := validateMultiNodeDestination(string(filepath.Separator), "validator", 1); err == nil {
		t.Fatal("文件系统根目录不能作为 multi-node 输出目录")
	}
	rootLink := filepath.Join(t.TempDir(), "root-link")
	if err := os.Symlink(string(filepath.Separator), rootLink); err != nil {
		t.Fatalf("创建根目录符号链接失败: %v", err)
	}
	if err := validateMultiNodeDestination(rootLink, "validator", 1); err == nil {
		t.Fatal("指向文件系统根目录的符号链接不能绕过 multi-node 输出边界")
	}
	if err := validateMultiNodeDestination(t.TempDir(), "validator", 0); err == nil {
		t.Fatal("验证者数量为零时必须在创建切片和目录前失败")
	}
}

func TestCleanupMultiNodeDirectoriesPreservesOutputSiblings(t *testing.T) {
	// 初始化失败的回滚范围只能覆盖本次计划创建的 validator 目录；输出根目录中的用户文件必须保留。
	outputDir := t.TempDir()
	validatorDir := filepath.Join(outputDir, "validator0")
	if err := os.Mkdir(validatorDir, 0o700); err != nil {
		t.Fatalf("创建待回滚验证者目录失败: %v", err)
	}
	sibling := filepath.Join(outputDir, "keep.txt")
	if err := os.WriteFile(sibling, []byte("保留"), 0o600); err != nil {
		t.Fatalf("写入同级文件失败: %v", err)
	}
	if err := cleanupMultiNodeDirectories([]string{validatorDir}); err != nil {
		t.Fatalf("清理本次节点目录失败: %v", err)
	}
	if _, err := os.Stat(validatorDir); !os.IsNotExist(err) {
		t.Fatalf("validator0 应被删除，实际 stat 错误: %v", err)
	}
	if content, err := os.ReadFile(sibling); err != nil || string(content) != "保留" {
		t.Fatalf("输出根目录同级文件必须保留，content=%q err=%v", content, err)
	}
}

func TestValidatorHostIncrementsIPv4WithoutOverflow(t *testing.T) {
	// 帮助文本承诺从起始 IPv4 为每个验证者递增地址；例如 validator1 必须使用 .2，
	// 不能像旧实现一样让全部 persistent peer 和 gRPC 配置都重复使用 .1。
	testCases := []struct {
		start    string
		index    int
		expected string
	}{
		{start: "192.168.0.1", index: 0, expected: "192.168.0.1"},
		{start: "192.168.0.1", index: 1, expected: "192.168.0.2"},
		{start: "192.168.0.254", index: 2, expected: "192.168.1.0"},
		{start: "localhost", index: 3, expected: "localhost"},
	}
	for _, testCase := range testCases {
		host, err := validatorHost(testCase.start, testCase.index)
		if err != nil || host != testCase.expected {
			t.Fatalf("起始地址 %q index=%d 应得到 %q，实际 host=%q err=%v", testCase.start, testCase.index, testCase.expected, host, err)
		}
	}
	for _, invalid := range []struct {
		start string
		index int
	}{
		{start: "not-an-ip", index: 0},
		{start: "::1", index: 0},
		{start: "255.255.255.255", index: 1},
		{start: "192.168.0.1", index: -1},
	} {
		if _, err := validatorHost(invalid.start, invalid.index); err == nil {
			t.Fatalf("非法起始地址/index 必须失败: %#v", invalid)
		}
	}
}

func TestMultiNodeCommandRejectsFixedChainConfigurationOverrides(t *testing.T) {
	// 开发链固定 Cosmos chain-id 和最低 gas 价格；CLI 不能接受任意值后又在 app.toml 中静默覆盖，
	// 否则 genesis、gentx 与节点启动配置会形成互相矛盾的签名域/费用策略。
	for _, testCase := range []struct {
		name      string
		extraArgs []string
	}{
		{name: "错误 chain id", extraArgs: []string{"--chain-id", "other-chain"}},
		{name: "带空格的非规范 chain id", extraArgs: []string{"--chain-id", " origins-dev-2 "}},
		{name: "错误最低 gas", extraArgs: []string{"--chain-id", originsTestnetChainID, "--minimum-gas-prices", "0uor"}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			rootDir := t.TempDir()
			outputDir := filepath.Join(rootDir, "network")
			rootCmd := NewRootCmd()
			args := []string{"multi-node", "--v", "1", "--output-dir", outputDir, "--validators-stake-amount", defaultValidatorStakeAmount}
			args = append(args, multiNodeRequiredOperatorArgs(t)...)
			rootCmd.SetArgs(append(args, testCase.extraArgs...))

			executeErr := svrcmd.Execute(rootCmd, clienthelpers.EnvPrefix, filepath.Join(rootDir, "command-home"))
			if executeErr == nil {
				t.Fatal("覆盖固定链配置必须返回错误")
			}
			if _, err := os.Stat(filepath.Join(outputDir, "validator0")); !os.IsNotExist(err) {
				t.Fatalf("固定配置校验失败前不应创建 validator0，实际 stat 错误: %v", err)
			}
		})
	}
}

func TestMultiNodeCommandRejectsNegativeStakeBeforeCreatingNode(t *testing.T) {
	// 纯解析器测试之外还要锁住 Cobra 真正入口，证明负数不会抵达 sdk.NewCoin 触发 panic，
	// 并且参数错误发生在 validator0 私钥和配置创建之前。
	rootDir := t.TempDir()
	outputDir := filepath.Join(rootDir, "network")
	rootCmd := NewRootCmd()
	rootCmd.SetArgs([]string{
		"multi-node",
		"--v", "1",
		"--output-dir", outputDir,
		"--chain-id", originsTestnetChainID,
		"--validators-stake-amount", "-1",
		"--run-operator", multiNodeTestOperator(t, 0x31),
		"--resource-operator", multiNodeTestOperator(t, 0x32),
		"--tokenomics-admin", multiNodeTestOperator(t, 0x33),
	})

	var executeErr error
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				t.Fatalf("负数质押不能导致命令 panic: %v", recovered)
			}
		}()
		executeErr = svrcmd.Execute(rootCmd, clienthelpers.EnvPrefix, filepath.Join(rootDir, "command-home"))
	}()
	if executeErr == nil {
		t.Fatal("负数质押必须返回可诊断错误")
	}
	if _, err := os.Stat(filepath.Join(outputDir, "validator0")); !os.IsNotExist(err) {
		t.Fatalf("参数校验失败前不应创建 validator0，实际 stat 错误: %v", err)
	}
}

func TestMultiNodeCommandRequiresOperatorsBeforeCreatingNode(t *testing.T) {
	validRun := multiNodeTestOperator(t, 0x41)
	validResource := multiNodeTestOperator(t, 0x42)
	validAdmin := multiNodeTestOperator(t, 0x43)
	zeroOperator, err := sdk.Bech32ifyAddressBytes("origins", make([]byte, 20))
	require.NoError(t, err)

	tests := []struct {
		name         string
		operatorArgs []string
		errorPart    string
	}{
		{
			name:         "missing run operator",
			operatorArgs: []string{"--resource-operator", validResource, "--tokenomics-admin", validAdmin},
			errorPart:    "--run-operator",
		},
		{
			name:         "missing resource operator",
			operatorArgs: []string{"--run-operator", validRun, "--tokenomics-admin", validAdmin},
			errorPart:    "--resource-operator",
		},
		{
			name:         "missing tokenomics admin",
			operatorArgs: []string{"--run-operator", validRun, "--resource-operator", validResource},
			errorPart:    "--tokenomics-admin",
		},
		{
			name:         "invalid run operator",
			operatorArgs: []string{"--run-operator", "not-an-address", "--resource-operator", validResource, "--tokenomics-admin", validAdmin},
			errorPart:    "--run-operator",
		},
		{
			name:         "zero resource operator",
			operatorArgs: []string{"--run-operator", validRun, "--resource-operator", zeroOperator, "--tokenomics-admin", validAdmin},
			errorPart:    "--resource-operator",
		},
		{
			name:         "invalid tokenomics admin",
			operatorArgs: []string{"--run-operator", validRun, "--resource-operator", validResource, "--tokenomics-admin", "not-an-address"},
			errorPart:    "--tokenomics-admin",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			rootDir := t.TempDir()
			outputDir := filepath.Join(rootDir, "network")
			rootCmd := NewRootCmd()
			args := []string{
				"multi-node",
				"--v", "1",
				"--output-dir", outputDir,
				"--chain-id", originsTestnetChainID,
				"--minimum-gas-prices", originsMinimumGasPrices,
			}
			rootCmd.SetArgs(append(args, test.operatorArgs...))

			executeErr := svrcmd.Execute(rootCmd, clienthelpers.EnvPrefix, filepath.Join(rootDir, "command-home"))

			require.ErrorContains(t, executeErr, test.errorPart)
			_, statErr := os.Stat(filepath.Join(outputDir, "validator0"))
			require.True(t, os.IsNotExist(statErr), "Operator 校验失败前不得创建 validator0: %v", statErr)
		})
	}
}
