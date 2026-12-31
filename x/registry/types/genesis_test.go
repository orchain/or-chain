package types_test

import (
	"bytes"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"orchain/x/registry/types"
)

// registryGenesisOwner 只为字段校验提供稳定的 20 字节账户，不依赖任何网络的运营地址。
func registryGenesisOwner(t *testing.T) string {
	t.Helper()
	owner, err := sdk.Bech32ifyAddressBytes("origins", bytes.Repeat([]byte{0x41}, 20))
	require.NoError(t, err)
	return owner
}

func TestGenesisState_Validate(t *testing.T) {
	owner := registryGenesisOwner(t)
	tests := []struct {
		desc     string
		genState *types.GenesisState
		valid    bool
	}{
		{
			desc:     "default is valid",
			genState: types.DefaultGenesis(),
			valid:    true,
		},
		{
			desc: "explicit empty records with next ids are valid",
			genState: &types.GenesisState{
				Params:         types.DefaultParams(),
				Agents:         []types.Agent{},
				Workflows:      []types.Workflow{},
				NextAgentId:    1,
				NextWorkflowId: 1,
			},
			valid: true,
		},
		{
			desc: "next agent id must be greater than existing ids",
			genState: &types.GenesisState{
				Params: types.DefaultParams(),
				Agents: []types.Agent{
					{
						BillingMode: types.AgentBillingModeFixed,
						AgentId:     1,
						Owner:       owner,
						Name:        "Visionary X",
						AgentType:   "vision",
						PriceUor:    testUOR(25),
						Status:      types.RegistryStatusActive,
					},
				},
				NextAgentId:    1,
				NextWorkflowId: 1,
			},
			valid: false,
		},
		{
			desc: "agent owner cannot be empty",
			genState: &types.GenesisState{
				Params: types.DefaultParams(),
				Agents: []types.Agent{
					{
						BillingMode: types.AgentBillingModeFixed,
						AgentId:     1,
						Name:        "Visionary X",
						AgentType:   "vision",
						PriceUor:    testUOR(25),
						Status:      types.RegistryStatusActive,
					},
				},
				NextAgentId:    2,
				NextWorkflowId: 1,
			},
			// Agent owner 运行时固定来自 creator，genesis 不能导入无 owner 的目录项。
			valid: false,
		},
		{
			desc: "agent name cannot exceed params max length",
			genState: &types.GenesisState{
				Params: types.DefaultParams(),
				Agents: []types.Agent{
					{
						BillingMode: types.AgentBillingModeFixed,
						AgentId:     1,
						Owner:       owner,
						// RegisterAgent 会按 max_agent_name_length 拒绝超长名称，genesis 不能绕过同一条链上约束。
						Name:      strings.Repeat("A", int(types.DefaultMaxAgentNameLength)+1),
						AgentType: "vision",
						PriceUor:  testUOR(25),
						Status:    types.RegistryStatusActive,
					},
				},
				NextAgentId:    2,
				NextWorkflowId: 1,
			},
			valid: false,
		},
		{
			desc: "agent summary cannot exceed params max length",
			genState: &types.GenesisState{
				Params: types.DefaultParams(),
				Agents: []types.Agent{
					{
						BillingMode: types.AgentBillingModeFixed,
						AgentId:     1,
						Owner:       owner,
						Name:        "Visionary X",
						AgentType:   "vision",
						// 摘要虽然可选，但只要提供就必须遵守 max_agent_summary_length。
						Summary:  strings.Repeat("s", int(types.DefaultMaxAgentSummaryLength)+1),
						PriceUor: testUOR(25),
						Status:   types.RegistryStatusActive,
					},
				},
				NextAgentId:    2,
				NextWorkflowId: 1,
			},
			valid: false,
		},
		{
			desc: "agent type cannot be empty",
			genState: &types.GenesisState{
				Params: types.DefaultParams(),
				Agents: []types.Agent{
					{
						BillingMode: types.AgentBillingModeFixed,
						AgentId:     1,
						Owner:       owner,
						Name:        "Unclassified Agent",
						// agent_type 用于分类展示和筛选，genesis 不能导入空分类 Agent。
						AgentType: " ",
						PriceUor:  testUOR(25),
						Status:    types.RegistryStatusActive,
					},
				},
				NextAgentId:    2,
				NextWorkflowId: 1,
			},
			valid: false,
		},
		{
			desc: "workflow status must be allowed",
			genState: &types.GenesisState{
				Params:      types.DefaultParams(),
				NextAgentId: 1,
				Workflows: []types.Workflow{
					{
						WorkflowId: 1,
						Owner:      owner,
						Name:       "Short Video",
						PriceUor:   testUOR(60),
						StepCount:  4,
						Status:     "archived",
					},
				},
				NextWorkflowId: 2,
			},
			valid: false,
		},
		{
			desc: "workflow owner cannot be empty",
			genState: &types.GenesisState{
				Params:      types.DefaultParams(),
				NextAgentId: 1,
				Workflows: []types.Workflow{
					{
						WorkflowId: 1,
						Name:       "Short Video",
						PriceUor:   testUOR(60),
						StepCount:  4,
						Status:     types.RegistryStatusActive,
					},
				},
				NextWorkflowId: 2,
			},
			// Workflow owner 同样由 creator 派生，空 owner 会让更新权限无法判断。
			valid: false,
		},
		{
			desc: "workflow name cannot exceed params max length",
			genState: &types.GenesisState{
				Params:      types.DefaultParams(),
				NextAgentId: 1,
				Workflows: []types.Workflow{
					{
						WorkflowId: 1,
						Owner:      owner,
						// RegisterWorkflow 的名称长度上限也必须在 genesis 导入时生效。
						Name:      strings.Repeat("W", int(types.DefaultMaxWorkflowNameLength)+1),
						PriceUor:  testUOR(60),
						StepCount: 4,
						Status:    types.RegistryStatusActive,
					},
				},
				NextWorkflowId: 2,
			},
			valid: false,
		},
		{
			desc: "workflow summary cannot exceed params max length",
			genState: &types.GenesisState{
				Params:      types.DefaultParams(),
				NextAgentId: 1,
				Workflows: []types.Workflow{
					{
						WorkflowId: 1,
						Owner:      owner,
						Name:       "Short Video",
						// Workflow 摘要同样是链上可见文本，不能通过 genesis 写入超出参数上限的值。
						Summary:   strings.Repeat("w", int(types.DefaultMaxWorkflowSummaryLength)+1),
						PriceUor:  testUOR(60),
						StepCount: 4,
						Status:    types.RegistryStatusActive,
					},
				},
				NextWorkflowId: 2,
			},
			valid: false,
		},
		{
			desc: "token billing agent can omit fixed price",
			genState: &types.GenesisState{
				Params: types.DefaultParams(),
				Agents: []types.Agent{
					{
						AgentId:            1,
						Owner:              owner,
						Name:               "Token Agent",
						AgentType:          "text",
						PriceUor:           testUOR(0),
						Status:             types.RegistryStatusActive,
						BillingMode:        types.AgentBillingModeToken,
						BaseUor:            testUOR(1),
						InputTokenRateUor:  testUOR(1),
						OutputTokenRateUor: testUOR(2),
						TokenRateUnit:      1000,
					},
				},
				NextAgentId:    2,
				NextWorkflowId: 1,
			},
			valid: true,
		},
		{
			desc: "token billing agent rejects non-zero fixed price",
			genState: &types.GenesisState{
				Params: types.DefaultParams(),
				Agents: []types.Agent{
					{
						AgentId:   1,
						Owner:     owner,
						Name:      "Ambiguous Token Agent",
						AgentType: "text",
						// token 计费的固定价必须为零；Genesis 不能绕过 MsgServer 注入第二套价格事实。
						PriceUor:           testUOR(1),
						Status:             types.RegistryStatusActive,
						BillingMode:        types.AgentBillingModeToken,
						BaseUor:            testUOR(1),
						InputTokenRateUor:  testUOR(1),
						OutputTokenRateUor: testUOR(2),
						TokenRateUnit:      1000,
					},
				},
				NextAgentId:    2,
				NextWorkflowId: 1,
			},
			valid: false,
		},
		{
			desc: "fixed billing agent rejects token rate unit",
			genState: &types.GenesisState{
				Params: types.DefaultParams(),
				Agents: []types.Agent{
					{
						AgentId:     1,
						Owner:       owner,
						Name:        "Ambiguous Fixed Agent",
						AgentType:   "image",
						PriceUor:    testUOR(6),
						Status:      types.RegistryStatusActive,
						BillingMode: types.AgentBillingModeFixed,
						// fixed 模式所有 token 字段都必须为零，不能只检查三个 Coin 而遗漏单位字段。
						TokenRateUnit: 1000,
					},
				},
				NextAgentId:    2,
				NextWorkflowId: 1,
			},
			valid: false,
		},
		{
			desc: "token billing agent requires usage rates",
			genState: &types.GenesisState{
				Params: types.DefaultParams(),
				Agents: []types.Agent{
					{
						AgentId:     1,
						Owner:       owner,
						Name:        "Broken Token Agent",
						AgentType:   "text",
						Status:      types.RegistryStatusActive,
						BillingMode: types.AgentBillingModeToken,
						BaseUor:     testUOR(1),
					},
				},
				NextAgentId:    2,
				NextWorkflowId: 1,
			},
			valid: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.desc, func(t *testing.T) {
			err := tc.genState.Validate()
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestGenesisStateRejectsInvalidUTF8RegistryText(t *testing.T) {
	owner := registryGenesisOwner(t)
	invalidUTF8 := string([]byte{0xff})
	for _, tc := range []struct {
		name   string
		mutate func(*types.GenesisState)
	}{
		{name: "agent name", mutate: func(gs *types.GenesisState) { gs.Agents[0].Name = invalidUTF8 }},
		{name: "agent summary", mutate: func(gs *types.GenesisState) { gs.Agents[0].Summary = invalidUTF8 }},
		{name: "agent type", mutate: func(gs *types.GenesisState) { gs.Agents[0].AgentType = invalidUTF8 }},
		{name: "agent cover uri", mutate: func(gs *types.GenesisState) { gs.Agents[0].CoverUri = invalidUTF8 }},
		{name: "agent metadata uri", mutate: func(gs *types.GenesisState) { gs.Agents[0].MetadataUri = invalidUTF8 }},
		{name: "workflow name", mutate: func(gs *types.GenesisState) { gs.Workflows[0].Name = invalidUTF8 }},
		{name: "workflow summary", mutate: func(gs *types.GenesisState) { gs.Workflows[0].Summary = invalidUTF8 }},
		{name: "workflow metadata uri", mutate: func(gs *types.GenesisState) { gs.Workflows[0].MetadataUri = invalidUTF8 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gs := &types.GenesisState{
				Params: types.DefaultParams(),
				Agents: []types.Agent{{
					AgentId: 1, Owner: owner, Name: "Agent", Summary: "summary", AgentType: "text", CoverUri: "ipfs://cover", PriceUor: testUOR(25), Status: types.RegistryStatusActive, MetadataUri: "ipfs://metadata", BillingMode: types.AgentBillingModeFixed,
				}},
				Workflows: []types.Workflow{{
					WorkflowId: 1, Owner: owner, Name: "Workflow", Summary: "summary", PriceUor: testUOR(60), StepCount: 2, Status: types.RegistryStatusActive, MetadataUri: "ipfs://metadata",
				}},
				NextAgentId: 2, NextWorkflowId: 2,
			}
			// Genesis JSON 必须能无损往返；非法 UTF-8 不能借手工 genesis 绕过 MsgServer 的文本边界。
			tc.mutate(gs)

			require.ErrorContains(t, gs.Validate(), "UTF-8")
		})
	}
}

func TestGenesisStateRejectsInvalidRegistryTimestamps(t *testing.T) {
	owner := registryGenesisOwner(t)
	for _, tc := range []struct {
		name   string
		mutate func(*types.GenesisState)
	}{
		{name: "negative agent created_at", mutate: func(gs *types.GenesisState) { gs.Agents[0].CreatedAt = -1 }},
		{name: "agent updated_at precedes created_at", mutate: func(gs *types.GenesisState) { gs.Agents[0].UpdatedAt = 99 }},
		{name: "negative workflow created_at", mutate: func(gs *types.GenesisState) { gs.Workflows[0].CreatedAt = -1 }},
		{name: "workflow updated_at precedes created_at", mutate: func(gs *types.GenesisState) { gs.Workflows[0].UpdatedAt = 99 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gs := &types.GenesisState{
				Params: types.DefaultParams(),
				Agents: []types.Agent{{
					AgentId: 1, Owner: owner, Name: "Agent", AgentType: "text", PriceUor: testUOR(25), Status: types.RegistryStatusActive, CreatedAt: 100, UpdatedAt: 100, BillingMode: types.AgentBillingModeFixed,
				}},
				Workflows: []types.Workflow{{
					WorkflowId: 1, Owner: owner, Name: "Workflow", PriceUor: testUOR(60), StepCount: 2, Status: types.RegistryStatusActive, CreatedAt: 100, UpdatedAt: 100,
				}},
				NextAgentId: 2, NextWorkflowId: 2,
			}
			// Genesis 不能导入无法按时间排序或解释版本先后的目录记录。
			tc.mutate(gs)

			require.ErrorContains(t, gs.Validate(), "timestamps")
		})
	}
}

func TestDefaultGenesisStartsWithoutDemoBusinessRecords(t *testing.T) {
	genState := types.DefaultGenesis()

	// 默认 genesis 只负责初始化模块参数和自增 ID，不再内置 Agent/Workflow 样例；
	// 真实开发数据必须通过 Msg 或 EVM precompile 创建，避免 API 启动后把演示记录当成生产数据返回。
	require.Empty(t, genState.Agents)
	require.Empty(t, genState.Workflows)
	require.Equal(t, uint64(1), genState.NextAgentId)
	require.Equal(t, uint64(1), genState.NextWorkflowId)
}

func TestNormalizeAgentBillingModeTrimsWhitespace(t *testing.T) {
	// genesis、CLI 和 EVM 入口都可能带入前后空白；归一化必须在同一个函数里完成，
	// 但开发阶段不再把空值改写为 fixed，避免无意保留旧协议兼容。
	require.Empty(t, types.NormalizeAgentBillingMode(""))
	require.Equal(t, types.AgentBillingModeToken, types.NormalizeAgentBillingMode(" token "))
}
