package cmd

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	cmtconfig "github.com/cometbft/cometbft/config"
	types "github.com/cometbft/cometbft/types"
	tmtime "github.com/cometbft/cometbft/types/time"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/client/tx"
	"github.com/cosmos/cosmos-sdk/crypto/hd"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	"github.com/cosmos/cosmos-sdk/server"
	srvconfig "github.com/cosmos/cosmos-sdk/server/config"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/cosmos-sdk/x/genutil"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	cosmosevmconfig "github.com/cosmos/evm/server/config"

	runtime "github.com/cosmos/cosmos-sdk/runtime"

	"orchain/app"
	"orchain/internal/platform"
	ortokenomicstypes "orchain/x/ortokenomics/types"
)

var (
	flagNodeDirPrefix           = "node-dir-prefix"
	flagPorts                   = "list-ports"
	flagNumValidators           = "v"
	flagOutputDir               = "output-dir"
	flagValidatorsAccountAmount = "validators-account-amount"
	flagValidatorsStakeAmount   = "validators-stake-amount"
	flagRunOperator             = "run-operator"
	flagResourceOperator        = "resource-operator"
	flagTokenomicsAdmin         = "tokenomics-admin"
	// 最低自委托与实际初始自质押必须分开配置；前者是验证者长期不能跌破的准入底线。
	flagValidatorsMinSelfDelegation = "validators-min-self-delegation"
	flagStartingIPAddress           = "starting-ip-address"
)

const nodeDirPerm = 0o755

const (
	// originsTestnetChainID 与 originsMinimumGasPrices 分别指定链身份和 1 gwei 最低费用策略。
	// multi-node 是 Docker 生产初始化的底层命令，不只是可任意命名的示例链，因此显式覆盖也必须拒绝。
	originsTestnetChainID   = "origins-dev-2"
	originsMinimumGasPrices = "1000000000uor"

	// minimumValidatorSelfDelegationFloor 是项目级验证者准入底线。CLI 可以显式提高最低值，
	// 但任何直接调用 multi-node 的路径都不能把它降到 1,024,000 OR 以下。
	minimumValidatorSelfDelegationFloor = "1024000000000000000000000"
	// defaultValidatorMinSelfDelegation 与默认实际质押都使用 1,024,000 OR；两者仍保持独立，
	// 这样部署者可以只提高实际质押，而不被迫提高长期最低自委托。
	defaultValidatorMinSelfDelegation = minimumValidatorSelfDelegationFloor
	defaultValidatorStakeAmount       = minimumValidatorSelfDelegationFloor
	// 普通本地链给每个验证者 2,048,000 OR 总余额；默认质押后仍保留同额 OR 用于 gas 和联调。
	defaultValidatorAccountAmount = "2048000000000000000000000"

	// maxTestnetValidators 限制一次命令可创建的本地验证者数量，防止错误参数耗尽文件描述符、端口和磁盘。
	maxTestnetValidators = 100
)

type initArgs struct {
	algo                     string
	chainID                  string
	keyringBackend           string
	minGasPrices             string
	nodeDirPrefix            string
	numValidators            int
	outputDir                string
	runOperator              string
	resourceOperator         string
	tokenomicsAdmin          string
	startingIPAddress        string
	validatorsAccountAmounts map[int]sdk.Coin
	validatorsStakesAmount   map[int]sdk.Coin
	// 逐验证者保存不带 denom 的最低自委托大整数，最终写入 MsgCreateValidator。
	validatorsMinSelfDelegations map[int]math.Int
	ports                        map[int]string
}

// NewTestnetMultiNodeCmd 返回用于初始化多验证者本地 testnet 文件的命令。
func NewTestnetMultiNodeCmd(mbm module.BasicManager, genBalIterator banktypes.GenesisBalancesIterator) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "multi-node",
		Short: "Initialize config directories & files for a multi-validator testnet running locally via separate processes (e.g. Docker Compose or similar)",
		Long: `multi-node will setup "v" number of directories and populate each with
necessary files (private validator, genesis, config, etc.) for running "v" validator nodes.

Booting up a network with these validator folders is intended to be used with Docker Compose,
or a similar setup where each node has a manually configurable IP address.

Note, strict routability for addresses is turned off in the config file.

Example:
	originsd multi-node --v 4 --output-dir ./.testnets --validators-stake-amount 1000000,200000,300000,400000 --list-ports 47222,50434,52851,44210
	`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			clientCtx, err := client.GetClientQueryContext(cmd)
			if err != nil {
				return err
			}

			serverCtx := server.GetServerContextFromCmd(cmd)
			config := serverCtx.Config

			args := initArgs{}
			args.outputDir, _ = cmd.Flags().GetString(flagOutputDir)
			args.keyringBackend, _ = cmd.Flags().GetString(flags.FlagKeyringBackend)
			args.chainID, _ = cmd.Flags().GetString(flags.FlagChainID)
			args.minGasPrices, _ = cmd.Flags().GetString(server.FlagMinGasPrices)
			args.nodeDirPrefix, _ = cmd.Flags().GetString(flagNodeDirPrefix)
			args.startingIPAddress, _ = cmd.Flags().GetString(flagStartingIPAddress)
			args.numValidators, _ = cmd.Flags().GetInt(flagNumValidators)
			args.algo, _ = cmd.Flags().GetString(flags.FlagKeyType)
			runOperatorRaw, err := cmd.Flags().GetString(flagRunOperator)
			if err != nil {
				return fmt.Errorf("read --%s: %w", flagRunOperator, err)
			}
			args.runOperator, err = platform.NormalizeOriginsAccountAddress(runOperatorRaw)
			if err != nil {
				// Operator 决定谁能回写执行事实，必须在创建 validator 目录和私钥前完成严格校验。
				return fmt.Errorf("validate --%s: %w", flagRunOperator, err)
			}
			resourceOperatorRaw, err := cmd.Flags().GetString(flagResourceOperator)
			if err != nil {
				return fmt.Errorf("read --%s: %w", flagResourceOperator, err)
			}
			args.resourceOperator, err = platform.NormalizeOriginsAccountAddress(resourceOperatorRaw)
			if err != nil {
				return fmt.Errorf("validate --%s: %w", flagResourceOperator, err)
			}
			tokenomicsAdminRaw, err := cmd.Flags().GetString(flagTokenomicsAdmin)
			if err != nil {
				return fmt.Errorf("read --%s: %w", flagTokenomicsAdmin, err)
			}
			args.tokenomicsAdmin, err = platform.NormalizeOriginsAccountAddress(tokenomicsAdminRaw)
			if err != nil {
				// Admin 可以修改经济参数和安排软件升级，必须由部署者显式提供，不能隐式复用业务 Operator。
				return fmt.Errorf("validate --%s: %w", flagTokenomicsAdmin, err)
			}
			if err := validateMultiNodeFixedConfig(args.chainID, args.minGasPrices); err != nil {
				return err
			}
			// 先计算最后一个地址即可同时验证 IPv4 格式和整个验证者范围不会越过 255.255.255.255；
			// 必须在创建 validator 目录和私钥前失败。
			if _, err := validatorHost(args.startingIPAddress, args.numValidators-1); err != nil {
				return err
			}

			// 最低自委托、实际质押和端口都是节点能否启动的前置条件；非法输入必须在创建目录/私钥前失败，
			// 不能静默跳过后回退默认值，也不能把负数传给会 panic 的 sdk.NewCoin。
			minimumRaw, err := cmd.Flags().GetString(flagValidatorsMinSelfDelegation)
			if err != nil {
				return fmt.Errorf("read %s: %w", flagValidatorsMinSelfDelegation, err)
			}
			args.validatorsMinSelfDelegations, err = parseValidatorMinSelfDelegations(minimumRaw, args.numValidators)
			if err != nil {
				return err
			}
			stakeRaw, err := cmd.Flags().GetString(flagValidatorsStakeAmount)
			if err != nil {
				return fmt.Errorf("read %s: %w", flagValidatorsStakeAmount, err)
			}
			args.validatorsStakesAmount, err = parseValidatorStakeAmounts(stakeRaw, args.numValidators)
			if err != nil {
				return err
			}
			if err := validateValidatorStakeMinimums(
				args.validatorsStakesAmount,
				args.validatorsMinSelfDelegations,
				args.numValidators,
			); err != nil {
				return err
			}
			accountRaw, err := cmd.Flags().GetString(flagValidatorsAccountAmount)
			if err != nil {
				return fmt.Errorf("read %s: %w", flagValidatorsAccountAmount, err)
			}
			args.validatorsAccountAmounts, err = parseValidatorAccountAmounts(accountRaw, args.validatorsStakesAmount, args.numValidators)
			if err != nil {
				return err
			}
			portsRaw, err := cmd.Flags().GetString(flagPorts)
			if err != nil {
				return fmt.Errorf("read %s: %w", flagPorts, err)
			}
			args.ports, err = parseValidatorPorts(portsRaw, args.numValidators)
			if err != nil {
				return err
			}
			// 校验函数会解析已存在父目录中的符号链接；后续初始化必须使用同一个规范路径，
			// 否则攻击者可以让预检看到安全路径、让 MkdirAll 实际写入链接目标。
			args.outputDir, err = resolveMultiNodeDestination(args.outputDir, args.nodeDirPrefix, args.numValidators)
			if err != nil {
				return err
			}

			return initTestnetFiles(clientCtx, cmd, config, mbm, genBalIterator, args)
		},
	}

	addTestnetFlagsToCmd(cmd)
	cmd.Flags().String(flagPorts, "", "Ports of nodes (default 26657,26654,26651,26648.. )")
	cmd.Flags().String(flagNodeDirPrefix, "validator", "Prefix the directory name for each node with (node results in node0, node1, ...)")
	cmd.Flags().String(flagValidatorsAccountAmount, defaultValidatorAccountAmount, "One positive uor account balance for all validators, or one comma-separated amount per validator")
	cmd.Flags().String(flagValidatorsStakeAmount, defaultValidatorStakeAmount, "One positive stake amount for all validators, or one comma-separated amount per validator")
	cmd.Flags().String(flagValidatorsMinSelfDelegation, defaultValidatorMinSelfDelegation, "One minimum self-delegation for all validators, or one comma-separated amount per validator; every value must be at least 1,024,000 OR")
	cmd.Flags().String(flagRunOperator, "", "Required Run Operator address for the new chain (origins Bech32 or 0x EVM)")
	cmd.Flags().String(flagResourceOperator, "", "Required Resource Operator address for the new chain (origins Bech32 or 0x EVM)")
	cmd.Flags().String(flagTokenomicsAdmin, "", "Required Tokenomics Admin Wallet for protocol parameters and upgrades (origins Bech32 or 0x EVM)")
	cmd.Flags().String(flagStartingIPAddress, "localhost", "Starting IP address (192.168.0.1 results in persistent peers list ID0@192.168.0.1:46656, ID1@192.168.0.2:46656, ...)")
	cmd.Flags().String(flags.FlagKeyringBackend, "test", "Select keyring's backend (os|file|test)")

	return cmd
}

// parseValidatorStakeAmounts 严格解析每个验证者的 uor 质押。
// 单值会复制给所有验证者；多值必须与 --v 完全一致，且每一项都必须是正整数。
func parseValidatorStakeAmounts(raw string, numValidators int) (map[int]sdk.Coin, error) {
	if err := validateValidatorCount(numValidators); err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimSpace(raw), ",")
	if len(parts) != 1 && len(parts) != numValidators {
		return nil, fmt.Errorf("%s must contain one amount or exactly %d amounts", flagValidatorsStakeAmount, numValidators)
	}
	parsed := make([]math.Int, len(parts))
	for index, part := range parts {
		amountText := strings.TrimSpace(part)
		amount, ok := math.NewIntFromString(amountText)
		if !ok || !amount.IsPositive() {
			return nil, fmt.Errorf("%s item %d must be a positive integer", flagValidatorsStakeAmount, index)
		}
		parsed[index] = amount
	}
	stakes := make(map[int]sdk.Coin, numValidators)
	for index := 0; index < numValidators; index++ {
		amount := parsed[0]
		if len(parsed) > 1 {
			amount = parsed[index]
		}
		stakes[index] = sdk.NewCoin(sdk.DefaultBondDenom, amount)
	}
	return stakes, nil
}

// parseValidatorMinSelfDelegations 严格解析逐验证者最低自委托，并强制项目级 1,024,000 OR 底线。
// 单值会复制给全部验证者；多值必须与 --v 完全一致。返回 math.Int 而不是 Coin，
// 因为 Cosmos MsgCreateValidator.min_self_delegation 本身没有 denom 字段。
func parseValidatorMinSelfDelegations(raw string, numValidators int) (map[int]math.Int, error) {
	if err := validateValidatorCount(numValidators); err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimSpace(raw), ",")
	if len(parts) != 1 && len(parts) != numValidators {
		return nil, fmt.Errorf("%s must contain one amount or exactly %d amounts", flagValidatorsMinSelfDelegation, numValidators)
	}
	floor, ok := math.NewIntFromString(minimumValidatorSelfDelegationFloor)
	if !ok {
		return nil, fmt.Errorf("internal minimum validator self-delegation floor is invalid")
	}
	parsed := make([]math.Int, len(parts))
	for index, part := range parts {
		amountText := strings.TrimSpace(part)
		amount, parsedOK := math.NewIntFromString(amountText)
		if !parsedOK || !amount.IsPositive() || amount.String() != amountText {
			return nil, fmt.Errorf("%s item %d must be a canonical positive integer", flagValidatorsMinSelfDelegation, index)
		}
		if amount.LT(floor) {
			return nil, fmt.Errorf(
				"%s item %d must be at least %s",
				flagValidatorsMinSelfDelegation,
				index,
				minimumValidatorSelfDelegationFloor,
			)
		}
		parsed[index] = amount
	}
	minimums := make(map[int]math.Int, numValidators)
	for index := 0; index < numValidators; index++ {
		minimum := parsed[0]
		if len(parsed) > 1 {
			minimum = parsed[index]
		}
		minimums[index] = minimum
	}
	return minimums, nil
}

// validateValidatorStakeMinimums 保证每个验证者的实际初始质押不低于自己的最低自委托。
// 最低自委托可以相同而实际质押不同；这里只校验安全下限，不强制运行中的投票权永久相等。
func validateValidatorStakeMinimums(
	stakes map[int]sdk.Coin,
	minimums map[int]math.Int,
	numValidators int,
) error {
	if err := validateValidatorCount(numValidators); err != nil {
		return err
	}
	for index := 0; index < numValidators; index++ {
		stake, stakeOK := stakes[index]
		if !stakeOK {
			return fmt.Errorf("missing parsed validator stake for index %d", index)
		}
		if stake.Denom != sdk.DefaultBondDenom {
			return fmt.Errorf("validator stake %d must use %s", index, sdk.DefaultBondDenom)
		}
		minimum, minimumOK := minimums[index]
		if !minimumOK {
			return fmt.Errorf("missing parsed validator minimum self delegation for index %d", index)
		}
		if stake.Amount.LT(minimum) {
			return fmt.Errorf(
				"validator %d stake %s is below minimum self delegation %s",
				index,
				stake.Amount.String(),
				minimum.String(),
			)
		}
	}
	return nil
}

// parseValidatorAccountAmounts 严格解析每个验证者的创世账户总余额，并确保足以支付对应自质押。
// 固定供应使用大额验证者储备，但共识投票权仍由独立 stake 参数决定；这里不能把两者混成同一个数值。
func parseValidatorAccountAmounts(raw string, stakes map[int]sdk.Coin, numValidators int) (map[int]sdk.Coin, error) {
	if err := validateValidatorCount(numValidators); err != nil {
		return nil, err
	}
	parts := strings.Split(strings.TrimSpace(raw), ",")
	if len(parts) != 1 && len(parts) != numValidators {
		return nil, fmt.Errorf("%s must contain one amount or exactly %d amounts", flagValidatorsAccountAmount, numValidators)
	}
	parsed := make([]math.Int, len(parts))
	for index, part := range parts {
		amountText := strings.TrimSpace(part)
		amount, ok := math.NewIntFromString(amountText)
		if !ok || !amount.IsPositive() {
			return nil, fmt.Errorf("%s item %d must be a positive integer", flagValidatorsAccountAmount, index)
		}
		parsed[index] = amount
	}

	balances := make(map[int]sdk.Coin, numValidators)
	for index := 0; index < numValidators; index++ {
		amount := parsed[0]
		if len(parsed) > 1 {
			amount = parsed[index]
		}
		stake, ok := stakes[index]
		if !ok {
			return nil, fmt.Errorf("missing parsed validator stake for index %d", index)
		}
		if stake.Denom != sdk.DefaultBondDenom {
			return nil, fmt.Errorf("validator stake %d must use %s", index, sdk.DefaultBondDenom)
		}
		if amount.LT(stake.Amount) {
			return nil, fmt.Errorf("%s item %d must be at least validator stake %s", flagValidatorsAccountAmount, index, stake.Amount.String())
		}
		balances[index] = sdk.NewCoin(sdk.DefaultBondDenom, amount)
	}
	return balances, nil
}

// parseValidatorPorts 严格解析每个验证者的 CometBFT RPC 端口。
// 空值使用项目的递减默认端口；显式列表必须数量完整、范围合法且互不重复。
func parseValidatorPorts(raw string, numValidators int) (map[int]string, error) {
	if err := validateValidatorCount(numValidators); err != nil {
		return nil, err
	}
	ports := make(map[int]string, numValidators)
	if strings.TrimSpace(raw) == "" {
		for index := 0; index < numValidators; index++ {
			ports[index] = strconv.Itoa(26657 - 3*index)
		}
		return ports, nil
	}
	parts := strings.Split(raw, ",")
	if len(parts) != numValidators {
		return nil, fmt.Errorf("%s must contain exactly %d ports", flagPorts, numValidators)
	}
	seen := make(map[int]struct{}, numValidators)
	// P2P、ABCI、gRPC、REST 与 Prometheus 端口由 multi-node 按验证者编号派生；
	// 显式 RPC 端口若占用其中任意一个，配置文件虽能生成，但节点会因 bind 冲突无法启动。
	reserved := make(map[int]string, numValidators*5)
	for index := 0; index < numValidators; index++ {
		reserved[26656-3*index] = fmt.Sprintf("validator %d P2P", index)
		reserved[26658-3*index] = fmt.Sprintf("validator %d ABCI", index)
		reserved[9090-2*index] = fmt.Sprintf("validator %d gRPC", index)
		reserved[1317-index] = fmt.Sprintf("validator %d REST", index)
		reserved[26660+index] = fmt.Sprintf("validator %d Prometheus", index)
	}
	for index, part := range parts {
		port, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("%s item %d must be an integer between 1 and 65535", flagPorts, index)
		}
		if _, exists := seen[port]; exists {
			return nil, fmt.Errorf("%s contains duplicate port %d", flagPorts, port)
		}
		if service, exists := reserved[port]; exists {
			return nil, fmt.Errorf("%s port %d conflicts with %s port", flagPorts, port, service)
		}
		seen[port] = struct{}{}
		ports[index] = strconv.Itoa(port)
	}
	return ports, nil
}

// validateValidatorCount 校验本地 testnet 规模，避免负数切片 panic 或无验证者 genesis。
func validateValidatorCount(numValidators int) error {
	if numValidators < 1 || numValidators > maxTestnetValidators {
		return fmt.Errorf("%s must be between 1 and %d", flagNumValidators, maxTestnetValidators)
	}
	return nil
}

// validateMultiNodeFixedConfig 校验 multi-node 生成物使用项目唯一允许的链身份和最低 gas 价格。
func validateMultiNodeFixedConfig(chainID string, minGasPrices string) error {
	// 不要 TrimSpace 后继续使用原字符串；chain-id 会进入 genesis 与 gentx 签名域，必须逐字节等于固定值。
	if chainID != originsTestnetChainID {
		return fmt.Errorf("%s must be %q", flags.FlagChainID, originsTestnetChainID)
	}
	if minGasPrices != originsMinimumGasPrices {
		return fmt.Errorf("%s must be %q", server.FlagMinGasPrices, originsMinimumGasPrices)
	}
	return nil
}

// validatorHost 返回指定验证者应使用的主机地址。
// localhost 表示所有节点运行在同一主机、依靠不同端口区分；IPv4 模式则按验证者编号递增，
// 与命令帮助中的 192.168.0.1、192.168.0.2 示例保持一致，并在 uint32 溢出前明确失败。
func validatorHost(startingAddress string, validatorIndex int) (string, error) {
	if validatorIndex < 0 {
		return "", fmt.Errorf("validator index must not be negative")
	}
	startingAddress = strings.TrimSpace(startingAddress)
	if startingAddress == "localhost" {
		return "localhost", nil
	}
	parsed := net.ParseIP(startingAddress)
	ipv4 := parsed.To4()
	if ipv4 == nil {
		return "", fmt.Errorf("%s must be localhost or a valid IPv4 address", flagStartingIPAddress)
	}
	base := uint64(binary.BigEndian.Uint32(ipv4))
	result := base + uint64(validatorIndex)
	if result > uint64(^uint32(0)) {
		return "", fmt.Errorf("%s range overflows IPv4 address space at validator %d", flagStartingIPAddress, validatorIndex)
	}
	addressBytes := make(net.IP, net.IPv4len)
	binary.BigEndian.PutUint32(addressBytes, uint32(result))
	return addressBytes.String(), nil
}

// validateMultiNodeDestination 在写文件前校验输出边界和目标节点目录。
// 目标 validator 目录必须尚不存在；这样失败回滚只会删除本次新建内容，不会覆盖或删除旧私钥。
func validateMultiNodeDestination(outputDir string, nodeDirPrefix string, numValidators int) error {
	_, err := resolveMultiNodeDestination(outputDir, nodeDirPrefix, numValidators)
	return err
}

// resolveMultiNodeDestination 校验输出边界并返回实际写入时必须使用的规范绝对路径。
// 输出目录可能尚不存在，因此要从最近的已存在祖先开始解析符号链接，再逐级拼回缺失后缀；
// 例如 `/tmp/link/new` 中 link 指向 `/srv/data` 时，返回 `/srv/data/new`，而不是继续使用可被替换的别名路径。
func resolveMultiNodeDestination(outputDir string, nodeDirPrefix string, numValidators int) (string, error) {
	if err := validateValidatorCount(numValidators); err != nil {
		return "", err
	}
	outputDir = strings.TrimSpace(outputDir)
	if outputDir == "" {
		return "", fmt.Errorf("%s must not be empty", flagOutputDir)
	}
	absOutputDir, err := filepath.Abs(outputDir)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", flagOutputDir, err)
	}
	canonicalOutputDir, err := resolvePathThroughExistingSymlinks(absOutputDir)
	if err != nil {
		return "", fmt.Errorf("resolve %s symlinks: %w", flagOutputDir, err)
	}
	volumeRoot := filepath.Clean(filepath.VolumeName(canonicalOutputDir) + string(filepath.Separator))
	if canonicalOutputDir == volumeRoot {
		return "", fmt.Errorf("%s must not be a filesystem root", flagOutputDir)
	}
	prefix := strings.TrimSpace(nodeDirPrefix)
	if prefix == "" || prefix != nodeDirPrefix || filepath.Base(prefix) != prefix || prefix == "." || prefix == ".." || strings.ContainsRune(prefix, 0) {
		return "", fmt.Errorf("%s must be a plain directory-name prefix without whitespace or path separators", flagNodeDirPrefix)
	}
	if info, statErr := os.Stat(canonicalOutputDir); statErr == nil && !info.IsDir() {
		return "", fmt.Errorf("%s must be a directory", flagOutputDir)
	} else if statErr != nil && !os.IsNotExist(statErr) {
		return "", fmt.Errorf("stat %s: %w", flagOutputDir, statErr)
	}
	for index := 0; index < numValidators; index++ {
		nodeDir := filepath.Join(canonicalOutputDir, fmt.Sprintf("%s%d", prefix, index))
		if filepath.Dir(nodeDir) != canonicalOutputDir {
			return "", fmt.Errorf("managed node directory escapes %s", flagOutputDir)
		}
		if _, statErr := os.Lstat(nodeDir); statErr == nil {
			return "", fmt.Errorf("refusing to overwrite existing node directory %q", nodeDir)
		} else if !os.IsNotExist(statErr) {
			return "", fmt.Errorf("stat node directory %q: %w", nodeDir, statErr)
		}
	}
	return canonicalOutputDir, nil
}

// resolvePathThroughExistingSymlinks 解析路径中已经存在部分的全部符号链接，并保留尚不存在的尾部组件。
// filepath.EvalSymlinks 要求整条路径存在；逐级向上找到可解析祖先，才能安全处理首次创建的输出目录。
func resolvePathThroughExistingSymlinks(path string) (string, error) {
	cursor := filepath.Clean(path)
	missingComponents := make([]string, 0)
	for {
		resolved, err := filepath.EvalSymlinks(cursor)
		if err == nil {
			for index := len(missingComponents) - 1; index >= 0; index-- {
				resolved = filepath.Join(resolved, missingComponents[index])
			}
			absolute, err := filepath.Abs(resolved)
			if err != nil {
				return "", err
			}
			return filepath.Clean(absolute), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cursor)
		if parent == cursor {
			return "", err
		}
		missingComponents = append(missingComponents, filepath.Base(cursor))
		cursor = parent
	}
}

func addTestnetFlagsToCmd(cmd *cobra.Command) {
	cmd.Flags().Int(flagNumValidators, 4, "Number of validators to initialize the testnet with")
	cmd.Flags().StringP(flagOutputDir, "o", "./.testnets", "Directory to store initialization data for the testnet")
	cmd.Flags().String(flags.FlagChainID, originsTestnetChainID, "Fixed Origins genesis chain-id")
	cmd.Flags().String(server.FlagMinGasPrices, originsMinimumGasPrices, "Fixed minimum gas prices required by Origins (1 gwei = 1000000000uor)")
	cmd.Flags().String(flags.FlagKeyType, string(hd.Secp256k1Type), "Key signing algorithm to generate keys for")

	// 兼容旧版 algo flag 名称。
	cmd.Flags().SetNormalizeFunc(func(f *pflag.FlagSet, name string) pflag.NormalizedName {
		if name == "algo" {
			name = flags.FlagKeyType
		}

		return pflag.NormalizedName(name)
	})
}

// initTestnetFiles 初始化可由独立进程运行的本地 testnet 文件。
func initTestnetFiles(
	clientCtx client.Context,
	cmd *cobra.Command,
	nodeConfig *cmtconfig.Config,
	mbm module.BasicManager,
	genBalIterator banktypes.GenesisBalancesIterator,
	args initArgs,
) (returnErr error) {
	// RunE 已确认所有目标节点目录原本不存在；记录本次创建的目录，
	// 任一步失败时只回滚这些目录，绝不能像旧逻辑一样删除整个 --output-dir。
	createdNodeDirs := make([]string, 0, args.numValidators)
	initializationComplete := false
	defer func() {
		if initializationComplete {
			return
		}
		if cleanupErr := cleanupMultiNodeDirectories(createdNodeDirs); cleanupErr != nil {
			returnErr = errors.Join(returnErr, cleanupErr)
		}
	}()

	if err := validateMultiNodeFixedConfig(args.chainID, args.minGasPrices); err != nil {
		return err
	}
	if _, err := validatorHost(args.startingIPAddress, args.numValidators-1); err != nil {
		return err
	}
	nodeIDs := make([]string, args.numValidators)
	valPubKeys := make([]cryptotypes.PubKey, args.numValidators)

	// 根命令注册的是 Cosmos EVM 扩展 app.toml 模板，模板会读取
	// EVM 与 JSON-RPC 字段；multi-node 必须传同一种 EVMAppConfig，不能传仅含
	// Cosmos SDK 基础字段的 config.Config，否则全新数据目录首次初始化会 panic。
	_, appConfigValue := initAppConfig()
	appConfig, ok := appConfigValue.(cosmosevmconfig.Config)
	if !ok {
		return fmt.Errorf("unexpected Origins app config type %T", appConfigValue)
	}
	appConfig.MinGasPrices = args.minGasPrices
	appConfig.API.Enable = false
	// multi-node 也用于开发链，最低 gas 价格必须和普通 init 生成的 app.toml 保持一致。
	appConfig.BaseConfig.MinGasPrices = args.minGasPrices
	appConfig.Telemetry.EnableHostnameLabel = false
	appConfig.Telemetry.Enabled = false
	appConfig.Telemetry.PrometheusRetentionTime = 0

	var (
		genAccounts     []authtypes.GenesisAccount
		genBalances     []banktypes.Balance
		genFiles        []string
		persistentPeers string
		gentxsFiles     []string
	)
	// 输出根目录可以包含用户的其他文件，因此只确保它存在，初始化失败时不把它加入回滚列表。
	if err := os.MkdirAll(args.outputDir, nodeDirPerm); err != nil {
		return fmt.Errorf("create testnet output directory: %w", err)
	}

	inBuf := bufio.NewReader(cmd.InOrStdin())
	for i := 0; i < args.numValidators; i++ {
		nodeDirName := fmt.Sprintf("%s%d", args.nodeDirPrefix, i)
		nodeDir := filepath.Join(args.outputDir, nodeDirName)
		gentxsDir := filepath.Join(args.outputDir, nodeDirName, "config", "gentx")

		nodeConfig.SetRoot(nodeDir)
		nodeConfig.Moniker = nodeDirName
		nodeConfig.RPC.ListenAddress = "tcp://0.0.0.0:" + args.ports[i]

		var err error
		// 用 Mkdir 原子拒绝预检后才出现的同名目录，避免竞态下覆盖并在回滚时删除他人节点。
		if err := os.Mkdir(nodeDir, nodeDirPerm); err != nil {
			return fmt.Errorf("create node directory %q: %w", nodeDir, err)
		}
		createdNodeDirs = append(createdNodeDirs, nodeDir)
		if err := os.Mkdir(filepath.Join(nodeDir, "config"), nodeDirPerm); err != nil {
			return fmt.Errorf("create node config directory: %w", err)
		}

		nodeIDs[i], valPubKeys[i], err = genutil.InitializeNodeValidatorFiles(nodeConfig)
		if err != nil {
			return err
		}

		validatorAddress, err := validatorHost(args.startingIPAddress, i)
		if err != nil {
			return err
		}
		memo := fmt.Sprintf("%s@%s:"+strconv.Itoa(26656-3*i), nodeIDs[i], validatorAddress)

		if persistentPeers == "" {
			persistentPeers = memo
		} else {
			persistentPeers = persistentPeers + "," + memo
		}

		genFiles = append(genFiles, nodeConfig.GenesisFile())

		kb, err := keyring.New(sdk.KeyringServiceName(), args.keyringBackend, nodeDir, inBuf, clientCtx.Codec)
		if err != nil {
			return err
		}

		keyringAlgos, _ := kb.SupportedAlgorithms()
		algo, err := keyring.NewSigningAlgoFromString(args.algo, keyringAlgos)
		if err != nil {
			return err
		}

		addr, secret, err := testutil.GenerateSaveCoinKey(kb, nodeDirName, "", true, algo)
		if err != nil {
			return err
		}

		info := map[string]string{"secret": secret}

		cliPrint, err := json.Marshal(info)
		if err != nil {
			return err
		}

		// 保存私钥助记词，方便本地测试节点恢复账户。
		file := filepath.Join(nodeDir, fmt.Sprintf("%v.json", "key_seed"))
		if err := writeSecretFile(file, nodeDir, cliPrint); err != nil {
			return err
		}

		accountFunds, accountOK := args.validatorsAccountAmounts[i]
		if !accountOK {
			// RunE 已为每个验证者解析创世总余额；缺项是内部不变量破坏，不能回退到另一套隐藏默认值。
			return fmt.Errorf("missing parsed validator account amount for index %d", i)
		}
		coins := sdk.Coins{accountFunds}

		genBalances = append(genBalances, banktypes.Balance{Address: addr.String(), Coins: coins.Sort()})
		genAccounts = append(genAccounts, authtypes.NewBaseAccount(addr, nil, 0, 0))

		var valTokens sdk.Coin
		valTokens, ok := args.validatorsStakesAmount[i]
		if !ok {
			// RunE 已要求每个验证者都有显式解析结果；缺项代表内部不变量被破坏，
			// 不能再静默回退到另一套隐藏默认值并生成与命令行不一致的 genesis。
			return fmt.Errorf("missing parsed validator stake for index %d", i)
		}
		minimumSelfDelegation, ok := args.validatorsMinSelfDelegations[i]
		if !ok {
			// 实际质押决定初始绑定量和投票权，最低自委托决定 Operator
			// 此后不能跌破的链上声明；缺少最低值时不能回退到旧的 1 uor。
			return fmt.Errorf("missing parsed validator minimum self delegation for index %d", i)
		}
		createValMsg, err := stakingtypes.NewMsgCreateValidator(
			sdk.ValAddress(addr).String(),
			valPubKeys[i],
			valTokens,
			stakingtypes.NewDescription(nodeDirName, "", "", "", ""),
			defaultValidatorCommissionRates(),
			minimumSelfDelegation,
		)
		if err != nil {
			return err
		}

		txBuilder := clientCtx.TxConfig.NewTxBuilder()
		if err := txBuilder.SetMsgs(createValMsg); err != nil {
			return err
		}

		txBuilder.SetMemo(memo)

		txFactory := tx.Factory{}
		txFactory = txFactory.
			WithChainID(args.chainID).
			WithMemo(memo).
			WithKeybase(kb).
			WithTxConfig(clientCtx.TxConfig)

		if err := tx.Sign(cmd.Context(), txFactory, nodeDirName, txBuilder, true); err != nil {
			return err
		}

		txBz, err := clientCtx.TxConfig.TxJSONEncoder()(txBuilder.GetTx())
		if err != nil {
			return err
		}
		file = filepath.Join(gentxsDir, fmt.Sprintf("%v.json", "gentx-"+nodeIDs[i]))
		gentxsFiles = append(gentxsFiles, file)
		if err := writeFile(file, gentxsDir, txBz); err != nil {
			return err
		}

		appConfig.GRPC.Address = net.JoinHostPort(validatorAddress, strconv.Itoa(9090-2*i))
		appConfig.API.Address = "tcp://localhost:" + strconv.Itoa(1317-i)
		srvconfig.WriteConfigFile(filepath.Join(nodeDir, "config", "app.toml"), appConfig)
	}

	if err := initGenFiles(clientCtx, mbm, args, genAccounts, genBalances, genFiles); err != nil {
		return err
	}
	// 复制 gentx 文件到每个验证者目录。
	for i := 0; i < args.numValidators; i++ {
		for _, file := range gentxsFiles {
			nodeDirName := fmt.Sprintf("%s%d", args.nodeDirPrefix, i)
			nodeDir := filepath.Join(args.outputDir, nodeDirName)
			gentxsDir := filepath.Join(nodeDir, "config", "gentx")

			yes, err := isSubDir(file, gentxsDir)
			if err != nil || yes {
				continue
			}
			_, err = copyFile(file, gentxsDir)
			if err != nil {
				return err
			}
		}
	}
	err := collectGenFiles(
		clientCtx, nodeConfig, nodeIDs, valPubKeys,
		genBalIterator,
		clientCtx.TxConfig.SigningContext().ValidatorAddressCodec(),
		persistentPeers, args,
	)
	if err != nil {
		return err
	}

	cmd.PrintErrf("Successfully initialized %d node directories\n", args.numValidators)
	initializationComplete = true
	return nil
}

// defaultValidatorCommissionRates 返回新建验证者的生产默认佣金参数。
// 初始佣金 30%、最高 30%、每次最多调整 2 个百分点；两次修改至少间隔 7 天由 OR Tokenomics 链上策略统一校验。
// 例如产生 100 OR 委托奖励时，验证者初始收取 30 OR，剩余 70 OR 按委托份额分给委托人。
func defaultValidatorCommissionRates() stakingtypes.CommissionRates {
	// 直接复用经济模块默认值，避免 multi-node 的 gentx 和最终 Genesis 采用不同佣金口径。
	params := ortokenomicstypes.DefaultParams()
	return stakingtypes.NewCommissionRates(
		math.LegacyMustNewDecFromStr(params.CommissionDefault),
		math.LegacyMustNewDecFromStr(params.CommissionMax),
		math.LegacyMustNewDecFromStr(params.CommissionMaxChange),
	)
}

// cleanupMultiNodeDirectories 删除本次 multi-node 调用新建的节点目录。
// 调用方只传入预检时确认不存在、随后由本次初始化创建的路径；逆序清理便于未来支持嵌套布局。
func cleanupMultiNodeDirectories(nodeDirs []string) error {
	var cleanupErr error
	for index := len(nodeDirs) - 1; index >= 0; index-- {
		if err := os.RemoveAll(nodeDirs[index]); err != nil {
			cleanupErr = errors.Join(cleanupErr, fmt.Errorf("remove partial node directory %q: %w", nodeDirs[index], err))
		}
	}
	return cleanupErr
}

func writeFile(file, dir string, contents []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("could not create directory %q: %w", dir, err)
	}

	if err := os.WriteFile(file, contents, 0o644); err != nil {
		return err
	}

	return nil
}

// writeSecretFile 只用于写入验证人助记词等不可公开的本地 testnet 凭据。
// 普通 genesis/gentx 可以按 0644 共享读取，但 key_seed 必须是 0600；
// O_EXCL 还能阻止旧文件或预置符号链接被静默覆盖，避免把新助记词写到攻击者选择的路径。
func writeSecretFile(file, dir string, contents []byte) error {
	if err := os.MkdirAll(dir, nodeDirPerm); err != nil {
		return fmt.Errorf("could not create secret directory %q: %w", dir, err)
	}

	handle, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create secret file %q: %w", file, err)
	}
	written, writeErr := handle.Write(contents)
	if writeErr == nil && written != len(contents) {
		writeErr = io.ErrShortWrite
	}
	if writeErr == nil {
		// 生成命令成功返回前把助记词刷入磁盘，避免突然掉电留下看似存在但内容不完整的恢复文件。
		writeErr = handle.Sync()
	}
	closeErr := handle.Close()
	if writeErr != nil {
		// 部分写入的助记词既不可恢复也可能误导操作者；失败时删除本次以 O_EXCL 新建的文件。
		_ = os.Remove(file)
		return fmt.Errorf("write secret file %q: %w", file, writeErr)
	}
	if closeErr != nil {
		_ = os.Remove(file)
		return fmt.Errorf("close secret file %q: %w", file, closeErr)
	}
	return nil
}

func initGenFiles(
	clientCtx client.Context, mbm module.BasicManager, args initArgs,
	genAccounts []authtypes.GenesisAccount, genBalances []banktypes.Balance,
	genFiles []string,
) error {
	appGenState := mbm.DefaultGenesis(clientCtx.Codec)
	if err := app.ConfigureOriginsOperatorGenesis(
		clientCtx.Codec,
		appGenState,
		args.runOperator,
		args.resourceOperator,
	); err != nil {
		// 最终 Genesis 必须在第一次写盘前已经包含两个有效 Operator，Docker 不再执行二次 JSON 修补。
		return fmt.Errorf("configure genesis operators: %w", err)
	}
	// Tokenomics Admin 与 Run/Resource Operator 使用独立配置字段；部署者可以显式为三种角色设置同一地址，
	// 但初始化器绝不再隐式复用，以免部署者误把业务热钱包变成协议超级管理员。
	if err := app.ConfigureOriginsTokenomicsAdminGenesis(clientCtx.Codec, appGenState, args.tokenomicsAdmin); err != nil {
		return fmt.Errorf("configure tokenomics admin: %w", err)
	}

	// 写入 genesis 中的账户列表。
	var authGenState authtypes.GenesisState
	clientCtx.Codec.MustUnmarshalJSON(appGenState[authtypes.ModuleName], &authGenState)

	accounts, err := authtypes.PackAccounts(genAccounts)
	if err != nil {
		return err
	}

	authGenState.Accounts = accounts
	appGenState[authtypes.ModuleName] = clientCtx.Codec.MustMarshalJSON(&authGenState)

	// 写入 genesis 中的账户余额和 supply。
	var bankGenState banktypes.GenesisState
	clientCtx.Codec.MustUnmarshalJSON(appGenState[banktypes.ModuleName], &bankGenState)

	bankGenState.Balances = banktypes.SanitizeGenesisBalances(genBalances)
	for _, bal := range bankGenState.Balances {
		bankGenState.Supply = bankGenState.Supply.Add(bal.Coins...)
	}
	appGenState[banktypes.ModuleName] = clientCtx.Codec.MustMarshalJSON(&bankGenState)

	appGenStateJSON, err := json.MarshalIndent(appGenState, "", "  ")
	if err != nil {
		return err
	}

	consensusParams := types.DefaultConsensusParams()
	if err := app.ApplyOriginsConsensusCadence(consensusParams); err != nil {
		return fmt.Errorf("apply Origins consensus cadence: %w", err)
	}
	genDoc := types.GenesisDoc{
		ChainID:         args.chainID,
		AppState:        appGenStateJSON,
		ConsensusParams: consensusParams,
		Validators:      nil,
	}

	// 为每个验证者生成并保存初始 genesis 文件。
	for i := 0; i < args.numValidators; i++ {
		if err := genDoc.SaveAs(genFiles[i]); err != nil {
			return err
		}
	}
	return nil
}

func collectGenFiles(
	clientCtx client.Context, nodeConfig *cmtconfig.Config,
	nodeIDs []string, valPubKeys []cryptotypes.PubKey,
	genBalIterator banktypes.GenesisBalancesIterator,
	valAddrCodec runtime.ValidatorAddressCodec, persistentPeers string,
	args initArgs,
) error {
	chainID := args.chainID
	numValidators := args.numValidators
	outputDir := args.outputDir
	nodeDirPrefix := args.nodeDirPrefix

	var appState json.RawMessage
	genTime := tmtime.Now()

	for i := 0; i < numValidators; i++ {
		nodeDirName := fmt.Sprintf("%s%d", nodeDirPrefix, i)
		nodeDir := filepath.Join(outputDir, nodeDirName)
		gentxsDir := filepath.Join(nodeDir, "config", "gentx")
		nodeConfig.Moniker = nodeDirName

		nodeConfig.SetRoot(nodeDir)

		nodeID, valPubKey := nodeIDs[i], valPubKeys[i]
		initCfg := genutiltypes.NewInitConfig(chainID, gentxsDir, nodeID, valPubKey)

		appGenesis, err := genutiltypes.AppGenesisFromFile(nodeConfig.GenesisFile())
		if err != nil {
			return err
		}

		nodeAppState, err := genutil.GenAppStateFromConfig(clientCtx.Codec, clientCtx.TxConfig, nodeConfig, initCfg, appGenesis, genBalIterator, genutiltypes.DefaultMessageValidator,
			valAddrCodec)
		if err != nil {
			return err
		}

		nodeConfig.P2P.PersistentPeers = persistentPeers
		nodeConfig.P2P.AllowDuplicateIP = true
		nodeConfig.P2P.ListenAddress = "tcp://0.0.0.0:" + strconv.Itoa(26656-3*i)
		nodeConfig.RPC.ListenAddress = "tcp://127.0.0.1:" + args.ports[i]
		nodeConfig.BaseConfig.ProxyApp = "tcp://127.0.0.1:" + strconv.Itoa(26658-3*i)
		nodeConfig.Instrumentation.PrometheusListenAddr = ":" + strconv.Itoa(26660+i)
		nodeConfig.Instrumentation.Prometheus = true
		cmtconfig.WriteConfigFile(filepath.Join(nodeConfig.RootDir, "config", "config.toml"), nodeConfig)
		if appState == nil {
			// 记录规范化应用状态；各验证者生成结果理论上不应不同。
			appState = nodeAppState
		}

		genFile := nodeConfig.GenesisFile()

		// 覆盖每个验证者的应用状态并统一 genesis time，但继续使用 initGenFiles 已校准的
		// consensus.params；ExportGenesisFileWithTime 会新建默认 Consensus，导致证据窗口退回旧值。
		appGenesis.ChainID = chainID
		appGenesis.GenesisTime = genTime
		appGenesis.AppState = appState
		appGenesis.Consensus.Validators = nil
		if err := genutil.ExportGenesisFile(appGenesis, genFile); err != nil {
			return err
		}
	}

	return nil
}

func copyFile(src, dstDir string) (int64, error) {
	// 从源路径提取文件名。
	fileName := filepath.Base(src)

	// 组装完整目标路径。
	dst := filepath.Join(dstDir, fileName)

	// 打开源文件。
	sourceFile, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer sourceFile.Close()

	// 创建目标文件。
	destinationFile, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	defer destinationFile.Close()

	// 将源文件内容复制到目标文件。
	bytesCopied, err := io.Copy(destinationFile, sourceFile)
	if err != nil {
		return 0, err
	}

	// 确保内容刷入目标文件。
	err = destinationFile.Sync()
	if err != nil {
		return 0, err
	}

	return bytesCopied, nil
}

// isSubDir 检查 src 是否位于 dstDir 目录内。
func isSubDir(src, dstDir string) (bool, error) {
	// 获取 src 和 dstDir 的绝对路径。
	absSrc, err := filepath.Abs(src)
	if err != nil {
		return false, err
	}
	absDstDir, err := filepath.Abs(dstDir)
	if err != nil {
		return false, err
	}

	// 检查 absSrc 是否位于 absDstDir 内部。
	relativePath, err := filepath.Rel(absDstDir, absSrc)
	if err != nil {
		return false, err
	}

	// 如果相对路径不会回退到父目录，说明 src 位于 dstDir 内部。
	isInside := !strings.HasPrefix(relativePath, "..") && !filepath.IsAbs(relativePath)
	return isInside, nil
}
