package cmd

import (
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/server"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestProjectFilesDoNotExposeScaffoldDenoms(t *testing.T) {
	repoRoot := repoRootForTest(t)
	paths := []string{
		filepath.Join(repoRoot, "config.yml"),
		filepath.Join(repoRoot, "cmd", "originsd", "cmd", "testnet_multi_node.go"),
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			content := string(mustReadFileForTest(t, path))

			// 链上原生资产、gas、staking、测试链配置统一使用 uor。
			// 锁住 Ignite 的明确示例 denom；不能禁止普通单词 token，否则合法的 Tokenomics 模块名会被误伤。
			require.NotContains(t, content, "testtoken")
			require.NotContains(t, content, "photino")
		})
	}
}

func TestMultiNodeCommandUsesOriginsGasDefaults(t *testing.T) {
	cmd := NewTestnetMultiNodeCmd(nil, banktypes.GenesisBalancesIterator{})
	flag := cmd.Flags().Lookup(server.FlagMinGasPrices)
	require.NotNil(t, flag)

	// multi-node 也是本地测试链入口，默认 gas 口径必须和节点初始化配置保持一致。
	require.Equal(t, "1000000000uor", flag.DefValue)
	require.Equal(t, "1000000000uor", flag.Value.String())
}

func TestMultiNodeCommandUsesRunnableValidatorStakeDefault(t *testing.T) {
	cmd := NewTestnetMultiNodeCmd(nil, banktypes.GenesisBalancesIterator{})
	stakeFlag := cmd.Flags().Lookup(flagValidatorsStakeAmount)
	minimumFlag := cmd.Flags().Lookup(flagValidatorsMinSelfDelegation)
	require.NotNil(t, stakeFlag)
	require.NotNil(t, minimumFlag)

	// 默认本地测试链必须直接满足项目的 1024 OR 验证者准入底线。
	// 最低自委托与实际初始质押虽然是独立参数，但默认值必须一致，且都不能回退到旧的 1 OR。
	const minimumValidatorSelfDelegationUor = "1024000000000000000000000"
	require.Equal(t, minimumValidatorSelfDelegationUor, stakeFlag.DefValue)
	require.Equal(t, minimumValidatorSelfDelegationUor, minimumFlag.DefValue)
	require.Equal(t, stakeFlag.DefValue, stakeFlag.Value.String())
	require.Equal(t, minimumFlag.DefValue, minimumFlag.Value.String())
}

func TestMultiNodeCommandUsesValidatorAccountFundsDefault(t *testing.T) {
	cmd := NewTestnetMultiNodeCmd(nil, banktypes.GenesisBalancesIterator{})
	flag := cmd.Flags().Lookup(flagValidatorsAccountAmount)
	require.NotNil(t, flag)

	// 普通本地 multi-node 默认给每个验证者 2048 OR 总余额；
	// 质押 1024 OR 后继续保留 1024 OR 用于 gas 和本地联调。远端固定供应仍会显式覆盖该总余额。
	const twoThousandFortyEightORUor = "2048000000000000000000000"
	require.Equal(t, twoThousandFortyEightORUor, flag.DefValue)
	require.Equal(t, flag.DefValue, flag.Value.String())
}

func TestIgniteConfigFundsUsableEighteenDecimalAccountsAndValidators(t *testing.T) {
	// Ignite 是项目要求的正式开发入口；1 gwei 最低 gas 价格下，旧的 10^5/10^8 uor
	// 连一个 gas 单位都付不起，而低于 10^18 uor 的验证者也没有 1 点共识投票权。
	var config struct {
		Accounts []struct {
			Name  string   `yaml:"name"`
			Coins []string `yaml:"coins"`
		} `yaml:"accounts"`
		Faucet struct {
			Coins []string `yaml:"coins"`
		} `yaml:"faucet"`
		Genesis struct {
			ChainID  string `yaml:"chain_id"`
			AppState struct {
				Ortokenomics struct {
					Admin *string `yaml:"admin"`
				} `yaml:"ortokenomics"`
				Run struct {
					Params struct {
						Operator *string `yaml:"default_run_operator"`
					} `yaml:"params"`
				} `yaml:"run"`
				Resource struct {
					Params struct {
						Operator *string `yaml:"default_resource_operator"`
					} `yaml:"params"`
				} `yaml:"resource"`
			} `yaml:"app_state"`
		} `yaml:"genesis"`
		Validators []struct {
			Name   string            `yaml:"name"`
			Bonded string            `yaml:"bonded"`
			Gentx  map[string]string `yaml:"gentx"`
		} `yaml:"validators"`
	}
	content := mustReadFileForTest(t, filepath.Join(repoRootForTest(t), "config.yml"))
	require.NoError(t, yaml.Unmarshal(content, &config))
	require.NotEmpty(t, config.Accounts)
	require.NotEmpty(t, config.Faucet.Coins)
	require.NotEmpty(t, config.Validators)
	// Ignite 默认会按项目名生成 chain-id；必须在 genesis 覆盖中固定为 origins-dev-2。
	require.Equal(t, "origins-dev-2", config.Genesis.ChainID)
	// 三个字段都必须显式留空。指针区分空字符串和缺失字段，避免模板意外指定账户或遗漏必填角色。
	state := config.Genesis.AppState
	for role, address := range map[string]*string{
		"admin":                     state.Ortokenomics.Admin,
		"default_run_operator":      state.Run.Params.Operator,
		"default_resource_operator": state.Resource.Params.Operator,
	} {
		if address == nil || *address != "" {
			t.Errorf("the shared Ignite template must leave %s explicitly empty", role)
		}
	}

	for _, account := range config.Accounts {
		require.NotEmpty(t, account.Coins, "Ignite account %s must have uor", account.Name)
		requireCoinAtLeastOneOR(t, account.Coins[0], "account "+account.Name)
	}
	for index, coin := range config.Faucet.Coins {
		requireCoinAtLeastOneOR(t, coin, "faucet coin "+sdkmath.NewInt(int64(index)).String())
	}
	for _, validator := range config.Validators {
		requireCoinAtLeastValidatorMinimum(t, validator.Bonded, "validator "+validator.Name)
		// Ignite 会单独生成 gentx，必须显式覆盖 SDK 自带佣金，才能与链默认值一致。
		require.Equal(t, "0.30", validator.Gentx["commission-rate"], validator.Name)
		require.Equal(t, "0.30", validator.Gentx["commission-max-rate"], validator.Name)
		require.Equal(t, "0.02", validator.Gentx["commission-max-change-rate"], validator.Name)
		if validator.Name == "alice" {
			// alice 同时是 Ignite 开发账户和验证者；账户资金必须覆盖 1024 OR
			// 自质押，否则配置虽然能解析，真正初始化 gentx 时仍会因余额不足失败。
			for _, account := range config.Accounts {
				if account.Name == "alice" {
					require.NotEmpty(t, account.Coins)
					requireCoinAtLeastValidatorMinimum(t, account.Coins[0], "account alice")
				}
			}
		}
	}
}

func requireCoinAtLeastOneOR(t *testing.T, coin string, label string) {
	t.Helper()
	// config.yml 的币值使用 Ignite 的 `<整数>uor` 格式；严格拆分后按大整数比较，避免 float64 丢失 18 位精度。
	require.True(t, strings.HasSuffix(coin, "uor"), "%s must use uor: %s", label, coin)
	amountText := strings.TrimSuffix(coin, "uor")
	amount, ok := sdkmath.NewIntFromString(amountText)
	require.True(t, ok, "%s must contain an integer amount: %s", label, coin)
	require.True(t, amount.GTE(sdkmath.NewInt(1_000_000_000_000_000_000)), "%s must fund at least 1 OR: %s", label, coin)
}

func requireCoinAtLeastValidatorMinimum(t *testing.T, coin string, label string) {
	t.Helper()
	// 验证者准入底线使用 1024×10^18 uor；按 math.Int 比较可避免
	// 22 位金额经过 uint64 或浮点数后溢出、截断。
	require.True(t, strings.HasSuffix(coin, "uor"), "%s must use uor: %s", label, coin)
	amountText := strings.TrimSuffix(coin, "uor")
	amount, ok := sdkmath.NewIntFromString(amountText)
	require.True(t, ok, "%s must contain an integer amount: %s", label, coin)
	minimum := sdkmath.NewIntFromBigInt(new(big.Int).Mul(big.NewInt(1024), big.NewInt(1_000_000_000_000_000_000)))
	require.True(t, amount.GTE(minimum), "%s must fund at least 1024 OR: %s", label, coin)
}

func repoRootForTest(t *testing.T) string {
	t.Helper()

	wd, err := os.Getwd()
	require.NoError(t, err)

	for {
		if _, err := os.Stat(filepath.Join(wd, "go.mod")); err == nil {
			return wd
		}

		parent := filepath.Dir(wd)
		require.NotEqual(t, wd, parent, "failed to find repository root from %s", wd)
		wd = parent
	}
}
