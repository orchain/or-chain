package cmd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	sdkmath "cosmossdk.io/math"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/codec/address"
	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	sdk "github.com/cosmos/cosmos-sdk/types"
	signing "github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/cosmos-sdk/x/genutil"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"orchain/app"
	"orchain/internal/platform"
	ortokenomicstypes "orchain/x/ortokenomics/types"
)

// 共用主网配置。当前单机入口只组装一个创世验证者，其余生产参数按已确认值校验。
type mainnetConfig struct {
	Network struct {
		Name    string `yaml:"name"`
		ChainID string `yaml:"cosmos_chain_id"`
		EVMID   uint64 `yaml:"evm_chain_id"`
		Image   string `yaml:"image"`
		// 兼容旧配置文件。新 Genesis 采用 SDK 初始化时写入的时间。
		LegacyGenesisTime string `yaml:"genesis_time_utc"`
	} `yaml:"network"`
	Wallets struct {
		Treasury  string `yaml:"treasury"`
		Bootstrap string `yaml:"bootstrap"`
		Admin     string `yaml:"tokenomics_admin"`
		Run       string `yaml:"run_operator"`
		Resource  string `yaml:"resource_operator"`
		Payout    string `yaml:"resource_payout"`
	} `yaml:"wallets"`
	Funds struct {
		Total       string `yaml:"total_or"`
		Treasury    string `yaml:"treasury_or"`
		Budget      string `yaml:"startup_budget_or"`
		OperatorGas string `yaml:"operator_gas_each_or"`
	} `yaml:"genesis_funds"`
	Validators []struct {
		Name       string `yaml:"name"`
		Owner      string `yaml:"wallet_address"`
		PubKey     string `yaml:"consensus_pubkey"`
		NodeID     string `yaml:"node_id"`
		Stake      string `yaml:"self_bond_or"`
		Commission int64  `yaml:"commission_percent"`
		Public     bool   `yaml:"accepts_public_delegation"`
	} `yaml:"validators"`
	Parameters map[string]string `yaml:"chain_parameters"`
	Server     struct {
		ValidatorHome string `yaml:"validator_data_dir"`
		RPCHome       string `yaml:"rpc_data_dir"`
		P2PPort       int    `yaml:"internal_p2p_port"`
		RPCP2PAddress string `yaml:"rpc_p2p_address"`
		// 保留本机 RPC 时，新填的固定对等节点作为额外连接。
		LocalRPCEnabled          bool   `yaml:"local_rpc_enabled"`
		ValidatorPersistentPeers string `yaml:"validator_persistent_peers"`
		BindAddress              string `yaml:"rpc_bind_address"`
		CometPort                int    `yaml:"comet_rpc_port"`
		RESTPort                 int    `yaml:"cosmos_rest_port"`
		HTTPPort                 int    `yaml:"evm_http_port"`
		EVMRPCURL                string `yaml:"evm_rpc_url"`
		EnableWS                 bool   `yaml:"evm_ws_enabled"`
		WSPort                   int    `yaml:"evm_ws_port"`
		EnableGRPC               bool   `yaml:"grpc_enabled"`
		BackupLocation           string `yaml:"backup_location"`
	} `yaml:"server"`
}

var (
	mainnetName    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,49}$`)
	mainnetNodeID  = regexp.MustCompile(`^[a-f0-9]{40}$`)
	mainnetImage   = regexp.MustCompile(`^(?:[a-z0-9][a-z0-9./_:-]*@)?sha256:[a-f0-9]{64}$`)
	mainnetHome    = regexp.MustCompile(`^/opt/origins-mainnet/[a-zA-Z0-9][a-zA-Z0-9_/-]*$`)
	mainnetPeerDNS = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
)

// Cosmos EVM 在创世时也检查最低 Gas 价格。注册固定用 20 万 Gas，手续费为 0.0002 OR。
const mainnetGentxGas uint64 = 200_000
const mainnetGentxFeeUOR int64 = 200_000_000_000_000

func decodeMainnetConfig(input io.Reader) (mainnetConfig, error) {
	var cfg mainnetConfig
	// 兼容先前没有开关的主网配置，仍默认在同一台机器运行两个节点。
	cfg.Server.LocalRPCEnabled = true
	decoder := yaml.NewDecoder(input)
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("检查主网 YAML 字段: %w", err)
	}
	if err := decoder.Decode(new(yaml.Node)); !errors.Is(err, io.EOF) {
		return cfg, errors.New("主网配置只能包含一份 YAML 文档")
	}
	if cfg.Network.ChainID != app.MainnetChainID || cfg.Network.EVMID != app.MainnetEVMChainID {
		return cfg, errors.New("主网链 ID 必须是 origins-1 / 786001")
	}
	if len(cfg.Validators) != 1 || !mainnetName.MatchString(cfg.Validators[0].Name) ||
		!cfg.Validators[0].Public || cfg.Validators[0].Stake != "10240000" ||
		cfg.Validators[0].Commission < 10 || cfg.Validators[0].Commission > 30 {
		return cfg, errors.New("当前单机入口需配置一个开放外部委托的验证者，自质押 1024 万 OR，初始佣金为 10%–30%")
	}
	if cfg.Funds.Total != "80000000000" || cfg.Funds.Treasury != "79900000000" ||
		cfg.Funds.Budget != "100000000" || cfg.Funds.OperatorGas != "10000" {
		return cfg, errors.New("创世资金必须按 800 亿、799 亿、1 亿和每个权限钱包 1 万 OR 填写")
	}
	if len(cfg.Parameters) != len(mainnetParameters) {
		return cfg, errors.New("chain_parameters 与主网参数定义不一致")
	}
	for _, parameter := range mainnetParameters {
		if cfg.Parameters[parameter.name] != parameter.input {
			return cfg, fmt.Errorf("演练参数 %s 必须为 %s", parameter.name, parameter.input)
		}
	}
	a, b := cfg.Server.ValidatorHome, cfg.Server.RPCHome
	if !mainnetHome.MatchString(a) || !mainnetHome.MatchString(b) ||
		filepath.Clean(a) != a || filepath.Clean(b) != b ||
		a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/") {
		return cfg, errors.New("两个节点必须各用 /opt/origins-mainnet/ 下的独立数据目录")
	}
	if cfg.Server.BindAddress != "127.0.0.1" || cfg.Server.EnableGRPC ||
		cfg.Server.P2PPort != 26656 {
		return cfg, errors.New("演练 RPC 只绑定 127.0.0.1，关闭 gRPC，内部 P2P 使用 26656")
	}
	ports := map[int]bool{}
	if cfg.Server.RPCP2PAddress != "" {
		if !validMainnetPeerEndpoint(cfg.Server.RPCP2PAddress, cfg.Server.P2PPort) {
			return cfg, errors.New("server.rpc_p2p_address 请填写其他服务器可达的 IP 或域名，端口为 26656")
		}
		// 只有发布 RPC 的 P2P 时，才需要预留宿主机的 26656。
		ports[cfg.Server.P2PPort] = cfg.Server.LocalRPCEnabled
	}
	if cfg.Server.ValidatorPersistentPeers == "" {
		if !cfg.Server.LocalRPCEnabled {
			return cfg, errors.New("关闭本机 RPC 前，请在 server.validator_persistent_peers 填入新 RPC 的固定对等节点")
		}
	} else {
		seen := map[string]bool{}
		for _, peer := range strings.Split(cfg.Server.ValidatorPersistentPeers, ",") {
			id, endpoint, ok := strings.Cut(peer, "@")
			if !ok || !mainnetNodeID.MatchString(id) || !validMainnetPeerEndpoint(endpoint, 0) || seen[id] {
				return cfg, fmt.Errorf("server.validator_persistent_peers 中的 %q 无效或重复，请填写 节点ID@域名或IP:端口，多项用英文逗号分隔", peer)
			}
			seen[id] = true
		}
	}
	for _, port := range []int{cfg.Server.CometPort, cfg.Server.RESTPort, cfg.Server.HTTPPort, cfg.Server.WSPort} {
		if port < 1024 || port > 65535 || ports[port] {
			return cfg, errors.New("查询端口须为 1024–65535、彼此不同，且不能占用已发布的 P2P 端口")
		}
		ports[port] = true
	}
	// 钱包接入地址独立于节点的监听地址。旧配置使用脚本实际绑定的本机端口。
	localRPCURL := fmt.Sprintf("http://%s:%d", cfg.Server.BindAddress, cfg.Server.HTTPPort)
	if cfg.Server.EVMRPCURL == "" {
		cfg.Server.EVMRPCURL = localRPCURL
	}
	if cfg.Server.EVMRPCURL != localRPCURL {
		endpoint, err := url.Parse(cfg.Server.EVMRPCURL)
		if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil ||
			endpoint.ForceQuery || endpoint.RawQuery != "" || endpoint.Fragment != "" ||
			(endpoint.EscapedPath() != "" && endpoint.EscapedPath() != "/") {
			return cfg, fmt.Errorf("server.evm_rpc_url 请填写本机地址 %s 或 HTTPS 域名，例如 https://rpc.example.org", localRPCURL)
		}
	}
	return cfg, nil
}

// 对等节点用该地址拨号。自己的公布地址使用标准端口，其他服务器可映射到不同端口。
func validMainnetPeerEndpoint(endpoint string, requiredPort int) bool {
	host, port, err := net.SplitHostPort(endpoint)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || number == 0 || (requiredPort != 0 && port != strconv.Itoa(requiredPort)) {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsGlobalUnicast()
	}
	domain := strings.ToLower(strings.TrimSuffix(host, "."))
	return len(domain) <= 253 && mainnetPeerDNS.MatchString(domain) && !strings.HasSuffix(domain, ".localhost")
}

// 金额在解码时已通过主网参数校验。创世用整数表示最小单位，避免浮点舍入。
func mainnetUOR(wholeOR string) sdkmath.Int {
	amount, _ := sdkmath.NewIntFromString(wholeOR)
	return amount.MulRaw(1_000_000_000_000_000_000)
}

func (cfg mainnetConfig) bootstrapFunds() sdkmath.Int {
	return mainnetUOR(cfg.Funds.Budget).Sub(mainnetUOR(cfg.Funds.OperatorGas).MulRaw(3)).
		Sub(mainnetUOR(cfg.Validators[0].Stake)).SubRaw(mainnetGentxFeeUOR)
}

func (cfg mainnetConfig) accounts() ([]genutil.GenesisAccount, error) {
	fields := []struct {
		name, value string
		funds       sdkmath.Int
	}{
		{"wallets.treasury", cfg.Wallets.Treasury, mainnetUOR(cfg.Funds.Treasury)},
		{"wallets.bootstrap", cfg.Wallets.Bootstrap, cfg.bootstrapFunds()},
		{"wallets.tokenomics_admin", cfg.Wallets.Admin, mainnetUOR(cfg.Funds.OperatorGas)},
		{"wallets.run_operator", cfg.Wallets.Run, mainnetUOR(cfg.Funds.OperatorGas)},
		{"wallets.resource_operator", cfg.Wallets.Resource, mainnetUOR(cfg.Funds.OperatorGas)},
		{"validators[0].wallet_address", cfg.Validators[0].Owner, mainnetUOR(cfg.Validators[0].Stake).AddRaw(mainnetGentxFeeUOR)},
	}
	if cfg.Wallets.Payout != "" {
		fields = append(fields, struct {
			name, value string
			funds       sdkmath.Int
		}{"wallets.resource_payout", cfg.Wallets.Payout, sdkmath.ZeroInt()})
	}
	seen := map[string]bool{}
	accounts := make([]genutil.GenesisAccount, 0, len(fields))
	for _, field := range fields {
		normalized, err := platform.NormalizeOriginsAccountAddress(field.value)
		if err != nil || normalized != field.value {
			return nil, fmt.Errorf("请填写 %s 的有效 origins1 公开地址", field.name)
		}
		if seen[normalized] {
			return nil, fmt.Errorf("%s 与其他角色共用了钱包地址", field.name)
		}
		raw, err := address.NewBech32Codec("origins").StringToBytes(normalized)
		if err != nil {
			return nil, fmt.Errorf("解析 %s: %w", field.name, err)
		}
		if app.IsReservedGenesisWalletAddress(raw) {
			return nil, fmt.Errorf("%s 必须是钱包地址，不能使用系统保留地址", field.name)
		}
		seen[normalized] = true
		if field.funds.IsPositive() {
			accounts = append(accounts, genutil.GenesisAccount{Address: normalized, Coins: sdk.NewCoins(sdk.NewCoin("uor", field.funds))})
		}
	}
	return accounts, nil
}

func (cfg mainnetConfig) validateIdentity() error {
	val := cfg.Validators[0]
	pubKey, err := base64.StdEncoding.Strict().DecodeString(val.PubKey)
	if err != nil || len(pubKey) != 32 || base64.StdEncoding.EncodeToString(pubKey) != val.PubKey ||
		bytes.Equal(pubKey, make([]byte, 32)) || !mainnetNodeID.MatchString(val.NodeID) {
		return errors.New("请从 identity 的输出复制共识公钥和节点 ID")
	}
	return nil
}

// 单机向导可直接使用本机节点的公开身份。用户显式填过的值必须与本机一致。
func (cfg *mainnetConfig) useLocalIdentity(pubkey, nodeID string) error {
	val := &cfg.Validators[0]
	if (val.PubKey != "" && val.PubKey != pubkey) || (val.NodeID != "" && val.NodeID != nodeID) {
		return errors.New("mainnet.yaml 中的共识公钥或节点 ID 与本机验证者不一致")
	}
	val.PubKey, val.NodeID = pubkey, nodeID
	return cfg.validateIdentity()
}

// CLI 只处理公开配置及创世文件。钱包和共识私钥继续由 originsd 的本地入口处理。
func newMainnetGenesisCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "mainnet-genesis <config|check-config|build|prepare|verify|check-gentx> <配置文件> [Genesis 或交易文件]", Short: "生成和校验主网单机创世文件", Args: cobra.RangeArgs(2, 3)}
	pubkey := cmd.Flags().String("local-pubkey", "", "通过本机验证者读取的共识公钥")
	nodeID := cmd.Flags().String("local-node-id", "", "通过本机验证者读取的节点 ID")
	image := cmd.Flags().String("local-image", "", "离线初始化时使用的本机镜像 ID")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		file, err := os.Open(args[1])
		if err != nil {
			return fmt.Errorf("打开主网配置: %w", err)
		}
		defer file.Close()
		cfg, err := decodeMainnetConfig(file)
		if err != nil {
			return err
		}
		if *image != "" {
			if cfg.Network.Image != "" || !strings.HasPrefix(*image, "sha256:") || !mainnetImage.MatchString(*image) {
				return errors.New("本机镜像 ID 仅适用于 network.image 留空的离线配置")
			}
			cfg.Network.Image = *image
		}
		if *pubkey != "" || *nodeID != "" {
			if err := cfg.useLocalIdentity(*pubkey, *nodeID); err != nil {
				return err
			}
		}
		val := cfg.Validators[0]
		if args[0] == "config" && len(args) == 2 {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]any{
				"chain_id": cfg.Network.ChainID, "evm_chain_id": cfg.Network.EVMID, "image": cfg.Network.Image,
				"name": val.Name, "owner": val.Owner, "pubkey": val.PubKey, "node_id": val.NodeID,
				"stake": mainnetUOR(val.Stake).String() + "uor", "validator_home": cfg.Server.ValidatorHome, "rpc_home": cfg.Server.RPCHome,
				"gentx_gas": mainnetGentxGas, "gentx_fee": fmt.Sprintf("%duor", mainnetGentxFeeUOR),
				"commission_rate": sdkmath.LegacyNewDecWithPrec(val.Commission, 2).String(),
				"comet_port":      cfg.Server.CometPort, "rest_port": cfg.Server.RESTPort, "http_port": cfg.Server.HTTPPort,
				"ws_enabled": cfg.Server.EnableWS, "ws_port": cfg.Server.WSPort, "backup_location": cfg.Server.BackupLocation,
				"rpc_p2p_address": cfg.Server.RPCP2PAddress, "local_rpc_enabled": cfg.Server.LocalRPCEnabled,
				"validator_persistent_peers": cfg.Server.ValidatorPersistentPeers,
				"evm_rpc_url":                cfg.Server.EVMRPCURL,
			})
		}
		clientCtx := client.GetClientContextFromCmd(cmd)
		if args[0] == "check-gentx" && len(args) == 3 {
			raw, err := os.ReadFile(args[2])
			if err != nil {
				return err
			}
			return cfg.verifyGentx(cmd, clientCtx, raw)
		}
		checkOnly := args[0] == "check-config" && len(args) == 2
		build := args[0] == "build"
		if !checkOnly && (len(args) != 3 || (!build && args[0] != "prepare" && args[0] != "verify")) {
			return errors.New("用法: mainnet-genesis config <配置> 或 mainnet-genesis build|prepare|verify <配置> <Genesis>")
		}
		accounts, err := cfg.accounts()
		if err != nil {
			return err
		}
		if !mainnetImage.MatchString(cfg.Network.Image) {
			return errors.New("network.image 必须使用固定的 sha256 镜像摘要")
		}
		if checkOnly {
			return nil
		}
		if err = cfg.validateIdentity(); err != nil {
			return err
		}
		genesis, err := genutiltypes.AppGenesisFromFile(args[2])
		if err != nil {
			return err
		}
		if genesis.ChainID != cfg.Network.ChainID || genesis.InitialHeight != 1 {
			return errors.New("Genesis 的链 ID 或起始高度与演练配置不符")
		}
		if genesis.GenesisTime.IsZero() {
			return errors.New("Genesis 缺少 SDK 初始化时写入的创世时间")
		}
		state := app.GenesisState{}
		if err := json.Unmarshal(genesis.AppState, &state); err != nil {
			return err
		}
		if build || args[0] == "prepare" {
			if build {
				accounts = cfg.automaticGenesisAccounts(accounts)
			}
			if err = cfg.prepareGenesis(clientCtx, genesis, state, args[2], accounts, build); err != nil {
				return err
			}
			roles := []string{"主钱包", "启动钱包", "Admin 管理钱包", "Run 执行钱包", "Resource 执行钱包", "验证者质押和注册手续费"}
			if build {
				roles[5] = "验证者手续费余额"
				roles = append(roles, "验证者创世自质押")
			}
			for index, account := range accounts {
				decimal := sdkmath.LegacyNewDecFromIntWithPrec(account.Coins.AmountOf("uor"), 18).String()
				wholeOR := strings.TrimSuffix(strings.TrimRight(decimal, "0"), ".")
				cmd.Printf("%s：%s，分配 %s OR\n", roles[index], account.Address, wholeOR)
			}
			return nil
		}
		return cfg.verifyGenesis(cmd, clientCtx, genesis, state, accounts)
	}
	return cmd
}

func mainnetStakingPoolAddress(name string) string {
	// 模块地址总是有效的账户字节；显式使用主网前缀，不受命令测试里的全局前缀影响。
	pool, _ := address.NewBech32Codec("origins").BytesToString(authtypes.NewModuleAddress(name))
	return pool
}

func (cfg mainnetConfig) automaticGenesisAccounts(accounts []genutil.GenesisAccount) []genutil.GenesisAccount {
	val := cfg.Validators[0]
	// 直接创世时自质押进 SDK 资金池，原先预拨的创世交易费留给 Owner 支付后续交易。
	for i := range accounts {
		if accounts[i].Address == val.Owner {
			accounts[i].Coins = sdk.NewCoins(sdk.NewInt64Coin("uor", mainnetGentxFeeUOR))
		}
	}
	return append(accounts, genutil.GenesisAccount{
		Address: mainnetStakingPoolAddress(stakingtypes.NotBondedPoolName),
		Coins:   sdk.NewCoins(sdk.NewCoin("uor", mainnetUOR(val.Stake))),
	})
}

func (cfg mainnetConfig) initialStaking(params stakingtypes.Params, genesisTime time.Time) (*stakingtypes.GenesisState, error) {
	val := cfg.Validators[0]
	owner, err := address.NewBech32Codec("origins").StringToBytes(val.Owner)
	if err != nil {
		return nil, err
	}
	operator, err := address.NewBech32Codec("originsvaloper").BytesToString(owner)
	if err != nil {
		return nil, err
	}
	key, err := base64.StdEncoding.Strict().DecodeString(val.PubKey)
	if err != nil {
		return nil, err
	}
	validator, err := stakingtypes.NewValidator(operator, &ed25519.PubKey{Key: key}, stakingtypes.Description{Moniker: val.Name})
	if err != nil {
		return nil, err
	}
	validator.MinSelfDelegation = mainnetUOR("1024000")
	validator.Commission = stakingtypes.NewCommission(sdkmath.LegacyNewDecWithPrec(val.Commission, 2),
		sdkmath.LegacyNewDecWithPrec(30, 2), sdkmath.LegacyNewDecWithPrec(2, 2))
	validator.Commission.UpdateTime = genesisTime
	// 从未绑定状态开始，SDK 创世时完成绑定并初始化分红和签名记录。
	validator, shares := validator.AddTokensFromDel(mainnetUOR(val.Stake))
	delegation := stakingtypes.NewDelegation(val.Owner, operator, shares)
	state := stakingtypes.NewGenesisState(params, []stakingtypes.Validator{validator}, []stakingtypes.Delegation{delegation})
	state.LastTotalPower = sdkmath.ZeroInt()
	return state, nil
}

func (cfg mainnetConfig) prepareGenesis(clientCtx client.Context, genesis *genutiltypes.AppGenesis, state app.GenesisState, path string, accounts []genutil.GenesisAccount, automatic bool) error {
	bank := banktypes.GetGenesisStateFromAppState(clientCtx.Codec, state)
	if len(bank.Balances) != 0 || !bank.Supply.IsZero() {
		return errors.New("准备创世需要全新的空账本")
	}
	if err := app.ConfigureOriginsOperatorGenesis(clientCtx.Codec, state, cfg.Wallets.Run, cfg.Wallets.Resource); err != nil {
		return err
	}
	if err := app.ConfigureOriginsTokenomicsAdminGenesis(clientCtx.Codec, state, cfg.Wallets.Admin); err != nil {
		return err
	}
	// 默认 init 保留历史测试链的社区税值，主网创世明确使用 0%。
	var dist struct {
		Params map[string]json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(state["distribution"], &dist); err != nil || dist.Params == nil {
		return errors.New("Genesis 缺少 Distribution 参数")
	}
	dist.Params["community_tax"] = json.RawMessage(`"0.000000000000000000"`)
	var distribution map[string]json.RawMessage
	if err := json.Unmarshal(state["distribution"], &distribution); err != nil {
		return err
	}
	params, err := json.Marshal(dist.Params)
	if err != nil {
		return err
	}
	distribution["params"] = params
	state["distribution"], err = json.Marshal(distribution)
	if err != nil {
		return err
	}
	if automatic {
		var staking stakingtypes.GenesisState
		if err := clientCtx.Codec.UnmarshalJSON(state["staking"], &staking); err != nil {
			return fmt.Errorf("读取创世质押参数: %w", err)
		}
		initial, err := cfg.initialStaking(staking.Params, genesis.GenesisTime)
		if err != nil {
			return err
		}
		state["staking"], err = clientCtx.Codec.MarshalJSON(initial)
		if err != nil {
			return err
		}
		// 这里只给资金池写银行余额；SDK 依据应用配置初始化模块账户及其权限。
		pool := accounts[len(accounts)-1]
		accounts = accounts[:len(accounts)-1]
		bank.Balances = []banktypes.Balance{{Address: pool.Address, Coins: pool.Coins}}
		bank.Supply = pool.Coins
		state["bank"], err = clientCtx.Codec.MarshalJSON(bank)
		if err != nil {
			return err
		}
	}
	genesis.AppState, err = json.Marshal(state)
	if err != nil {
		return err
	}
	if err := verifyMainnetParameters(genesis); err != nil {
		return err
	}
	if err := genutil.ExportGenesisFile(genesis, path); err != nil {
		return err
	}
	return genutil.AddGenesisAccounts(clientCtx.Codec, address.NewBech32Codec("origins"), accounts, false, path)
}

func (cfg mainnetConfig) verifyGenesis(cmd *cobra.Command, clientCtx client.Context, genesis *genutiltypes.AppGenesis, state app.GenesisState, accounts []genutil.GenesisAccount) error {
	if err := verifyMainnetParameters(genesis); err != nil {
		return err
	}
	var staking stakingtypes.GenesisState
	if err := clientCtx.Codec.UnmarshalJSON(state["staking"], &staking); err != nil {
		return fmt.Errorf("读取 Genesis 质押状态: %w", err)
	}
	if len(genesis.Consensus.Validators) != 0 {
		return errors.New("Genesis 的顶层共识列表必须为空，由应用初始化验证者")
	}
	var genutilState genutiltypes.GenesisState
	if err := clientCtx.Codec.UnmarshalJSON(state["genutil"], &genutilState); err != nil {
		return fmt.Errorf("读取 Genesis 创世交易: %w", err)
	}
	switch len(genutilState.GenTxs) {
	case 0:
		expected, err := cfg.initialStaking(staking.Params, genesis.GenesisTime)
		if err != nil {
			return err
		}
		want, err := clientCtx.Codec.MarshalJSON(expected)
		if err != nil {
			return err
		}
		got, err := clientCtx.Codec.MarshalJSON(&staking)
		if err != nil || !bytes.Equal(got, want) {
			return errors.New("Genesis 的验证者身份、佣金或自质押与配置不符")
		}
		accounts = cfg.automaticGenesisAccounts(accounts)
	case 1:
		// 旧版创世文件包含 gentx，仍验证签名并原样复用其 Genesis。
		if len(staking.Validators) != 0 || len(staking.Delegations) != 0 {
			return errors.New("已签名 Genesis 的验证者必须由原创世交易生成")
		}
		if err := cfg.verifyGentx(cmd, clientCtx, genutilState.GenTxs[0]); err != nil {
			return err
		}
	default:
		return errors.New("单机 Genesis 不能包含多份创世交易")
	}
	var tokenomics ortokenomicstypes.GenesisState
	if err := clientCtx.Codec.UnmarshalJSON(state["ortokenomics"], &tokenomics); err != nil || tokenomics.Admin != cfg.Wallets.Admin || tokenomics.PendingAdmin != "" {
		return errors.New("Genesis 的 Admin 地址或待交接状态与配置不符")
	}
	for module, wanted := range map[string]string{"run": cfg.Wallets.Run, "resource": cfg.Wallets.Resource} {
		var raw struct {
			Params map[string]json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(state[module], &raw); err != nil {
			return err
		}
		operator := "default_" + module + "_operator"
		var actual string
		if err := json.Unmarshal(raw.Params[operator], &actual); err != nil || actual != wanted {
			return fmt.Errorf("Genesis 的 %s 执行钱包与配置不符", module)
		}
	}
	bank := banktypes.GetGenesisStateFromAppState(clientCtx.Codec, state)
	if len(bank.Balances) != len(accounts) || !bank.Supply.Equal(sdk.NewCoins(sdk.NewCoin("uor", mainnetUOR(cfg.Funds.Total)))) {
		return errors.New("Genesis 账户数量或供应量与资金表不符")
	}
	expected := make(map[string]sdk.Coins, len(accounts))
	for _, account := range accounts {
		expected[account.Address] = account.Coins
	}
	for _, actual := range bank.Balances {
		if coins, found := expected[actual.Address]; !found || !coins.Equal(actual.Coins) {
			return fmt.Errorf("Genesis 余额与资金表不符: %s", actual.Address)
		}
		delete(expected, actual.Address)
	}
	return nil
}

func (cfg mainnetConfig) verifyGentx(cmd *cobra.Command, clientCtx client.Context, raw json.RawMessage) error {
	tx, err := clientCtx.TxConfig.TxJSONDecoder()(raw)
	if err != nil {
		return err
	}
	standard, ok := tx.(authsigning.Tx)
	fee := sdk.NewCoins(sdk.NewInt64Coin("uor", mainnetGentxFeeUOR))
	if !ok || len(tx.GetMsgs()) != 1 || !standard.GetFee().Equal(fee) || standard.GetGas() != mainnetGentxGas ||
		standard.GetTimeoutHeight() != 0 || standard.GetUnordered() {
		return errors.New("创世交易必须是固定手续费 0.0002 OR 的单条验证者注册交易")
	}
	val := cfg.Validators[0]
	msg, ok := tx.GetMsgs()[0].(*stakingtypes.MsgCreateValidator)
	owner, err := address.NewBech32Codec("origins").StringToBytes(val.Owner)
	if err != nil {
		return err
	}
	wantOperator, err := address.NewBech32Codec("originsvaloper").BytesToString(owner)
	if err != nil {
		return err
	}
	if !ok || msg == nil || msg.ValidatorAddress != wantOperator || msg.Description.Moniker != val.Name ||
		msg.Value.Denom != "uor" || msg.Value.Amount.IsNil() || msg.MinSelfDelegation.IsNil() ||
		msg.Commission.Rate.IsNil() || msg.Commission.MaxRate.IsNil() || msg.Commission.MaxChangeRate.IsNil() ||
		!msg.Value.Equal(sdk.NewCoin("uor", mainnetUOR(val.Stake))) ||
		!msg.MinSelfDelegation.Equal(mainnetUOR("1024000")) ||
		!msg.Commission.Rate.Equal(sdkmath.LegacyNewDecWithPrec(val.Commission, 2)) ||
		!msg.Commission.MaxRate.Equal(sdkmath.LegacyNewDecWithPrec(30, 2)) ||
		!msg.Commission.MaxChangeRate.Equal(sdkmath.LegacyNewDecWithPrec(2, 2)) {
		return errors.New("创世交易的验证者、质押或佣金与配置不符")
	}
	var pub *ed25519.PubKey
	if msg.Pubkey != nil {
		pub, _ = msg.Pubkey.GetCachedValue().(*ed25519.PubKey)
	}
	if pub == nil || base64.StdEncoding.EncodeToString(pub.Key) != val.PubKey ||
		!strings.HasPrefix(standard.GetMemo(), val.NodeID+"@") {
		return errors.New("创世交易的共识公钥或节点 ID 与配置不符")
	}
	signatures, err := standard.GetSignaturesV2()
	if err != nil || len(signatures) != 1 || signatures[0].PubKey == nil || signatures[0].Sequence != 0 ||
		!bytes.Equal(signatures[0].PubKey.Address().Bytes(), owner) {
		return errors.New("创世交易签名者必须是指定的验证者钱包")
	}
	sig := signatures[0]
	data, ok := sig.Data.(*signing.SingleSignatureData)
	if !ok || data.SignMode != signing.SignMode_SIGN_MODE_DIRECT {
		return errors.New("请使用与当前链版本匹配的 originsd 签署创世交易")
	}
	// SDK 的 gentx 使用离线序号和账户号 0。用相同的链 ID 重算签名，拒绝篡改及其他链的交易。
	signBytes, err := authsigning.GetSignBytesAdapter(cmd.Context(), clientCtx.TxConfig.SignModeHandler(), data.SignMode,
		authsigning.SignerData{ChainID: cfg.Network.ChainID, Address: val.Owner, PubKey: sig.PubKey}, tx)
	if err != nil || !sig.PubKey.VerifySignature(signBytes, data.Signature) {
		return errors.New("创世交易签名无效或链 ID 不符")
	}
	return nil
}

// 同一表校验 YAML 输入及应用生成的参数。空路径代表由部署配置或链代码保证的值。
type mainnetParameter struct{ name, input, path, expected string }

var mainnetParameters = []mainnetParameter{
	{"community_tax_percent", "0", "distribution.params.community_tax", "0.000000000000000000"},
	{"minimum_gas_price", "1000000000uor", "feemarket.params.min_gas_price", "1000000000.000000000000000000"},
	{"commit_wait_ms", "500", "", ""},
	{"block_max_gas", "50000000", "@block.max_gas", "50000000"},
	{"block_max_bytes", "22020096", "@block.max_bytes", "22020096"},
	{"sdk_mint_inflation_enabled", "false", "mint.params.inflation_max", "0.000000000000000000"},
	{"security_rewards_enabled", "true", "ortokenomics.params.paused", "false"},
	{"reward_reference_seconds", "192", "ortokenomics.params.reward_epoch_seconds", "192"},
	{"reward_stake_unit_or", "1024000", "ortokenomics.params.stake_unit_uor", "1024000000000000000000000"},
	{"base_reference_reward_or", "129.526892960497", "ortokenomics.params.base_epoch_reward_uor", "129526892960497000000"},
	{"reward_multiplier", "1.0", "ortokenomics.params.reward_multiplier", "1.000000000000000000"},
	{"annual_mint_cap_percent", "8", "ortokenomics.params.annual_mint_cap", "0.080000000000000000"},
	{"gas_burn_percent", "80", "", ""},
	{"gas_reward_pool_percent", "20", "", ""},
	{"gas_reward_min_validator_stake_or", "102400000", "", ""},
	{"min_validator_self_bond_or", "1024000", "ortokenomics.params.min_validator_self_bond_uor", "1024000000000000000000000"},
	{"public_delegation_self_bond_or", "10240000", "ortokenomics.params.public_delegation_threshold_uor", "10240000000000000000000000"},
	{"min_external_delegation_or", "1", "", ""},
	{"unbonding_seconds", "86400", "staking.params.unbonding_time", "86400s"},
	{"max_validators", "1000", "staking.params.max_validators", "1000"},
	{"commission_min_percent", "10", "ortokenomics.params.commission_min", "0.100000000000000000"},
	{"commission_max_percent", "30", "ortokenomics.params.commission_max", "0.300000000000000000"},
	{"commission_default_percent", "30", "ortokenomics.params.commission_default", "0.300000000000000000"},
	{"commission_update_interval_seconds", "604800", "ortokenomics.params.commission_update_seconds", "604800"},
	{"commission_max_change_percentage_points", "2", "ortokenomics.params.commission_max_change", "0.020000000000000000"},
	{"signed_blocks_window", "20000", "slashing.params.signed_blocks_window", "20000"},
	{"min_signed_percent", "95", "slashing.params.min_signed_per_window", "0.950000000000000000"},
	{"downtime_jail_seconds", "600", "slashing.params.downtime_jail_duration", "600s"},
	{"downtime_slash_percent", "0.01", "slashing.params.slash_fraction_downtime", "0.000100000000000000"},
	{"double_sign_slash_percent", "5", "slashing.params.slash_fraction_double_sign", "0.050000000000000000"},
	{"registry_agent_name_max", "64", "registry.params.max_agent_name_length", "64"},
	{"registry_agent_summary_max", "512", "registry.params.max_agent_summary_length", "512"},
	{"registry_workflow_name_max", "64", "registry.params.max_workflow_name_length", "64"},
	{"registry_workflow_summary_max", "512", "registry.params.max_workflow_summary_length", "512"},
	{"registry_agent_type_max", "64", "registry.params.max_agent_type_length", "64"},
	{"registry_cover_uri_max", "2048", "registry.params.max_cover_uri_length", "2048"},
	{"registry_metadata_uri_max", "2048", "registry.params.max_metadata_uri_length", "2048"},
	{"run_input_uri_max", "512", "run.params.max_input_uri_length", "512"},
	{"run_result_uri_max", "512", "run.params.max_result_uri_length", "512"},
	{"run_timeout_seconds", "18000", "run.params.run_timeout_seconds", "18000"},
	{"resource_name_max", "64", "resource.params.max_resource_name_length", "64"},
	{"resource_region_max", "32", "resource.params.max_region_length", "32"},
	{"resource_activation_timeout_seconds", "86400", "resource.params.activation_timeout_seconds", "86400"},
	{"resource_max_month_periods", "12", "resource.params.max_month_period_count", "12"},
	{"resource_max_year_periods", "3", "resource.params.max_year_period_count", "3"},
}

func verifyMainnetParameters(genesis *genutiltypes.AppGenesis) error {
	if genesis.Consensus == nil || genesis.Consensus.Params == nil ||
		genesis.Consensus.Params.Block.MaxGas != 50_000_000 || genesis.Consensus.Params.Block.MaxBytes != 22_020_096 {
		return errors.New("Genesis 单块 Gas 或大小上限与演练值不符")
	}
	var values map[string]any
	decoder := json.NewDecoder(bytes.NewReader(genesis.AppState))
	decoder.UseNumber()
	if err := decoder.Decode(&values); err != nil {
		return err
	}
	for _, parameter := range mainnetParameters {
		if parameter.path == "" || parameter.path[0] == '@' {
			continue
		}
		var value any = values
		for _, part := range strings.Split(parameter.path, ".") {
			section, _ := value.(map[string]any)
			value = section[part]
		}
		actual := fmt.Sprint(value)
		if parameter.expected == "true" || parameter.expected == "false" {
			if _, ok := value.(bool); !ok {
				return fmt.Errorf("Genesis 参数 %s 不符", parameter.path)
			}
		}
		if actual != parameter.expected {
			return fmt.Errorf("Genesis 参数 %s 预期 %s，实际 %s", parameter.path, parameter.expected, actual)
		}
	}
	return nil
}
