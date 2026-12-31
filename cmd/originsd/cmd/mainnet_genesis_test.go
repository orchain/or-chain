package cmd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"orchain/internal/platform"
)

func TestMainnetConfigRejectsUnsafeInputs(t *testing.T) {
	// 使用独立的创世样例验证参数约束，测试不依赖实际节点的部署配置。
	path := filepath.Join("testdata", "mainnet.yaml")
	sample, err := os.ReadFile(path)
	require.NoError(t, err)

	config, err := decodeMainnetConfig(strings.NewReader(string(sample)))
	require.NoError(t, err)
	require.Equal(t, "origins-1", config.Network.ChainID)
	require.Equal(t, uint64(786001), config.Network.EVMID)
	// 创世样例只保存网络身份，不能在 .env 缺失时提供另一个可用的镜像。
	require.Empty(t, config.Network.Image)
	require.Equal(t, "89729999999800000000000000", config.bootstrapFunds().String())
	// 专用测试服务器沿用各服务的默认端口，查询接口仍仅供本机访问。
	require.Equal(t, 26656, config.Server.P2PPort)
	require.Equal(t, 26657, config.Server.CometPort)
	require.Equal(t, 1317, config.Server.RESTPort)
	require.Equal(t, 8545, config.Server.HTTPPort)
	require.Equal(t, 8546, config.Server.WSPort)
	require.Equal(t, "127.0.0.1", config.Server.BindAddress)
	require.False(t, config.Server.EnableGRPC)
	commission20 := strings.Replace(string(sample), "commission_percent: 30", "commission_percent: 20", 1)
	config, err = decodeMainnetConfig(strings.NewReader(commission20))
	require.NoError(t, err)
	require.Equal(t, int64(20), config.Validators[0].Commission)

	for _, edited := range []string{
		strings.Replace(string(sample), "786001", "786002", 1),
		strings.Replace(string(sample), "origins-1", "origins-dev-2", 1),
		strings.Replace(string(sample), "127.0.0.1", "0.0.0.0", 1),
		strings.Replace(string(sample), "evm_ws_port: 8546", "evm_ws_port: 8545", 1),
		strings.Replace(string(sample), "treasury:", "private_key:", 1),
		strings.Replace(string(sample), "10000\"", "100000\"", 1),
		strings.Replace(string(sample), "commission_percent: 30", "commission_percent: 31", 1),
		// 追加第二份 YAML 文档，避免注释调整后测试仍在验证原始内容。
		string(sample) + "\n---\n{}\n",
	} {
		_, err = decodeMainnetConfig(strings.NewReader(edited))
		require.Error(t, err)
	}
}

func TestMainnetConfigRPCPeerEndpoint(t *testing.T) {
	sample := mustReadFileForTest(t, writeMainnetConfigFixture(t))
	for _, tc := range []struct {
		name     string
		endpoint string
		restPort int
		valid    bool
	}{
		{"留空保留本机部署", "", 1317, true},
		{"对外IPv4", "203.0.113.10:26656", 1317, true},
		{"私网跨机IPv4", "10.0.0.8:26656", 1317, true},
		{"对外域名", "peer.example.net:26656", 1317, true},
		{"对外IPv6", "[2001:db8::1]:26656", 1317, true},
		{"禁止通配地址", "0.0.0.0:26656", 1317, false},
		{"禁止回环地址", "127.0.0.1:26656", 1317, false},
		{"禁止本机域名", "localhost:26656", 1317, false},
		{"禁止URL", "https://peer.example.net:26656", 1317, false},
		{"使用标准端口", "peer.example.net:1234", 1317, false},
		{"端口不能和查询共用", "peer.example.net:26656", 26656, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 从测试样例构造输入，通过 CLI 输出验证接入地址。
			var values map[string]any
			require.NoError(t, yaml.Unmarshal(sample, &values))
			server := values["server"].(map[string]any)
			server["rpc_p2p_address"] = tc.endpoint
			server["cosmos_rest_port"] = tc.restPort
			payload, err := yaml.Marshal(values)
			require.NoError(t, err)
			configPath := filepath.Join(t.TempDir(), "mainnet.yaml")
			require.NoError(t, os.WriteFile(configPath, payload, 0o600))
			cmd := newMainnetGenesisCmd()
			output := new(bytes.Buffer)
			cmd.SetOut(output)
			cmd.SetErr(output)
			cmd.SetArgs([]string{"config", configPath})
			if !tc.valid {
				require.Error(t, cmd.Execute())
				return
			}
			require.NoError(t, cmd.Execute())
			var result map[string]any
			require.NoError(t, json.Unmarshal(output.Bytes(), &result))
			require.Equal(t, tc.endpoint, result["rpc_p2p_address"])
		})
	}
}

func TestMainnetConfigValidatorPeers(t *testing.T) {
	const peer = "1111111111111111111111111111111111111111@peer.example.net:26656"
	sample := mustReadFileForTest(t, writeMainnetConfigFixture(t))
	for _, tc := range []struct {
		name        string
		localRPC    any
		peers       string
		wantEnabled bool
		wantError   string
	}{
		{"兼容旧配置", nil, "", true, ""},
		{"同机部署接入远程节点", true, peer, true, ""},
		{"只启动验证者", false, peer + ",2222222222222222222222222222222222222222@[2001:db8::1]:36656", false, ""},
		{"关闭本机RPC却未指定替代节点", false, "", false, "server.validator_persistent_peers"},
		{"拒绝查询URL", true, strings.Replace(peer, "peer.example.net", "https://peer.example.net", 1), false, "server.validator_persistent_peers"},
		{"拒绝无效端口", true, strings.Replace(peer, "26656", "65536", 1), false, "server.validator_persistent_peers"},
		{"拒绝本机回环", true, strings.Replace(peer, "peer.example.net", "127.0.0.1", 1), false, "server.validator_persistent_peers"},
		{"拒绝重复节点身份", true, peer + "," + peer, false, "server.validator_persistent_peers"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 从独立的创世样例构造输入，以脚本消费的 CLI JSON 验证默认值与跨机选项。
			var values map[string]any
			require.NoError(t, yaml.Unmarshal(sample, &values))
			server := values["server"].(map[string]any)
			delete(server, "local_rpc_enabled")
			if tc.localRPC != nil {
				server["local_rpc_enabled"] = tc.localRPC
			}
			server["validator_persistent_peers"] = tc.peers
			payload, err := yaml.Marshal(values)
			require.NoError(t, err)
			configPath := filepath.Join(t.TempDir(), "mainnet.yaml")
			require.NoError(t, os.WriteFile(configPath, payload, 0o600))
			cmd := newMainnetGenesisCmd()
			output := new(bytes.Buffer)
			cmd.SetOut(output)
			cmd.SetErr(output)
			cmd.SetArgs([]string{"config", configPath})
			if tc.wantError != "" {
				require.ErrorContains(t, cmd.Execute(), tc.wantError)
				return
			}
			require.NoError(t, cmd.Execute())
			var result map[string]any
			require.NoError(t, json.Unmarshal(output.Bytes(), &result))
			require.Equal(t, tc.wantEnabled, result["local_rpc_enabled"])
			require.Equal(t, tc.peers, result["validator_persistent_peers"])
		})
	}
}

func TestMainnetConfigEVMRPCURL(t *testing.T) {
	sample := mustReadFileForTest(t, writeMainnetConfigFixture(t))
	for _, tc := range []struct {
		name, input, want string
	}{
		{"兼容旧配置并使用实际端口", "", "http://127.0.0.1:18545"},
		{"本机演练", "http://127.0.0.1:18545", "http://127.0.0.1:18545"},
		{"公网域名", "https://rpc.example.org", "https://rpc.example.org"},
		{"拒绝与本机端口不一致", "http://127.0.0.1:8545", ""},
		{"拒绝公网明文地址", "http://rpc.example.org", ""},
		{"拒绝带凭据的地址", "https://user@rpc.example.org", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 使用不同的本机端口，确保旧配置也能得到真实的钱包接入地址。
			var values map[string]any
			require.NoError(t, yaml.Unmarshal(sample, &values))
			server := values["server"].(map[string]any)
			server["evm_http_port"] = 18545
			delete(server, "evm_rpc_url")
			if tc.input != "" {
				server["evm_rpc_url"] = tc.input
			}
			payload, err := yaml.Marshal(values)
			require.NoError(t, err)
			path := filepath.Join(t.TempDir(), "mainnet.yaml")
			require.NoError(t, os.WriteFile(path, payload, 0o600))
			cmd := newMainnetGenesisCmd()
			output := new(bytes.Buffer)
			cmd.SetOut(output)
			cmd.SetErr(output)
			cmd.SetArgs([]string{"config", path})
			if tc.want == "" {
				require.ErrorContains(t, cmd.Execute(), "server.evm_rpc_url")
				return
			}
			require.NoError(t, cmd.Execute())
			var result map[string]any
			require.NoError(t, json.Unmarshal(output.Bytes(), &result))
			require.Equal(t, tc.want, result["evm_rpc_url"])
		})
	}
}

func TestMainnetCheckConfigWithoutGenesisTime(t *testing.T) {
	path := writeMainnetConfigFixture(t)
	cmd := newMainnetGenesisCmd()
	cmd.SetArgs([]string{"check-config", path})
	require.NoError(t, cmd.Execute())
}

func TestMainnetCheckConfigRejectsSystemWallets(t *testing.T) {
	for _, raw := range [][]byte{
		authtypes.NewModuleAddress(authtypes.FeeCollectorName),
		authtypes.NewModuleAddress("gov"),
		platform.ResourcePrecompileAddress.Bytes(),
	} {
		address, err := bech32.ConvertAndEncode("origins", raw)
		require.NoError(t, err)
		path := writeMainnetConfigFixture(t)
		sample := string(mustReadFileForTest(t, path))
		role := strings.Index(sample, "  treasury:")
		require.NotEqual(t, -1, role)
		end := role + strings.IndexByte(sample[role:], '\n')
		config := sample[:role] + `  treasury: "` + address + `"` + sample[end:]
		require.NoError(t, os.WriteFile(path, []byte(config), 0o600))

		// 预检在创世分配前识别系统保留地址。
		cmd := newMainnetGenesisCmd()
		cmd.SetArgs([]string{"check-config", path})
		require.ErrorContains(t, cmd.Execute(), "系统保留地址")
	}
}

func writeMainnetConfigFixture(t *testing.T) string {
	t.Helper()
	sample, err := os.ReadFile(filepath.Join("testdata", "mainnet.yaml"))
	require.NoError(t, err)
	require.NotContains(t, string(sample), "genesis_time_utc:")
	// 模拟部署入口交给旧版 CLI 的生效配置。测试专用的固定摘要不依赖部署环境或实际镜像仓库。
	image := "registry.example.org/origins:origins-1-test@sha256:" + strings.Repeat("a", 64)
	config := strings.Replace(string(sample), "network:\n", "network:\n  image: "+image+"\n", 1)

	// 为各个必填角色提供独立的测试地址，只验证配置预检。
	for index, role := range []string{"treasury", "bootstrap", "tokenomics_admin", "run_operator", "resource_operator", "wallet_address"} {
		address, err := bech32.ConvertAndEncode("origins", bytes.Repeat([]byte{byte(index + 1)}, 20))
		require.NoError(t, err)
		config = strings.Replace(config, role+`: ""`, role+`: "`+address+`"`, 1)
	}
	path := filepath.Join(t.TempDir(), "mainnet.yaml")
	require.NoError(t, os.WriteFile(path, []byte(config), 0o600))
	return path
}

func TestMainnetBuildWithoutWalletSignature(t *testing.T) {
	configPath, home := writeMainnetConfigFixture(t), t.TempDir()
	path := filepath.Join(home, "config", "genesis.json")
	run := func(args ...string) error {
		cmd := NewRootCmd()
		cmd.SetOut(&bytes.Buffer{})
		cmd.SetErr(&bytes.Buffer{})
		if args[0] == "init" {
			args = append(args, "--home", home)
		} else {
			cmd.PersistentFlags().String("home", home, "")
		}
		cmd.SetArgs(args)
		return cmd.Execute()
	}
	require.NoError(t, run("init", "origins-validator-01", "--chain-id", "origins-1"))
	// 只给生成器公开的链上身份，验证从未提供钱包签名的创世文件。
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	identity := []string{"--local-pubkey", key, "--local-node-id", strings.Repeat("a", 40)}
	require.NoError(t, run(append([]string{"mainnet-genesis", "build", configPath, path}, identity...)...))
	require.NoError(t, run(append([]string{"mainnet-genesis", "verify", configPath, path}, identity...)...))

	var doc struct {
		AppState struct {
			Genutil struct {
				GenTxs []json.RawMessage `json:"gen_txs"`
			}
			Staking struct {
				Validators  []struct{ Tokens string }
				Delegations []struct{ Shares string }
			}
			Bank struct {
				Supply []struct{ Amount string }
			}
		} `json:"app_state"`
	}
	require.NoError(t, json.Unmarshal(mustReadFileForTest(t, path), &doc))
	require.Empty(t, doc.AppState.Genutil.GenTxs)
	require.Len(t, doc.AppState.Staking.Validators, 1)
	require.Len(t, doc.AppState.Staking.Delegations, 1)
	require.Equal(t, "10240000000000000000000000", doc.AppState.Staking.Validators[0].Tokens)
	require.Equal(t, "10240000000000000000000000.000000000000000000", doc.AppState.Staking.Delegations[0].Shares)
	require.Len(t, doc.AppState.Bank.Supply, 1)
	require.Equal(t, "80000000000000000000000000000", doc.AppState.Bank.Supply[0].Amount)

	// 篡改自质押份额后，校验必须拒绝该文件。
	bad := strings.Replace(string(mustReadFileForTest(t, path)), `"shares": "10240000000000000000000000.000000000000000000"`, `"shares": "1.000000000000000000"`, 1)
	require.NoError(t, os.WriteFile(path, []byte(bad), 0o600))
	require.ErrorContains(t, run(append([]string{"mainnet-genesis", "verify", configPath, path}, identity...)...), "自质押")
}

func TestMainnetSetupUsesLocalIdentityWithoutOverwritingConfiguredIdentity(t *testing.T) {
	path := filepath.Join("testdata", "mainnet.yaml")
	file, err := os.Open(path)
	require.NoError(t, err)
	defer file.Close()
	config, err := decodeMainnetConfig(file)
	require.NoError(t, err)

	// 首次部署自动使用本机公钥，重跑时同一个身份可以继续使用。
	publicKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32))
	nodeID := strings.Repeat("a", 40)
	require.NoError(t, config.useLocalIdentity(publicKey, nodeID))
	require.NoError(t, config.useLocalIdentity(publicKey, nodeID))
	require.ErrorContains(t, config.useLocalIdentity(publicKey, strings.Repeat("b", 40)), "与本机验证者不一致")
}
