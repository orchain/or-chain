package keeper_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/stretchr/testify/require"

	"orchain/x/registry/keeper"
	"orchain/x/registry/types"
)

func TestMsgRegisterAgent(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)

	resp, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     creator,
		Name:        "Visionary X",
		Summary:     "用于图像理解的演示 Agent",
		AgentType:   "vision",
		CoverUri:    "ipfs://agent-cover",
		PriceUor:    testUOR(25),
		MetadataUri: "ipfs://agent-meta",
	})
	require.NoError(t, err)
	require.Equal(t, uint64(1), resp.AgentId)

	agent, err := f.keeper.GetAgent(f.ctx, resp.AgentId)
	require.NoError(t, err)
	require.Equal(t, resp.AgentId, agent.AgentId)
	require.Equal(t, creator, agent.Owner)
	require.Equal(t, "Visionary X", agent.Name)
	require.Equal(t, types.RegistryStatusActive, agent.Status)
	require.True(t, agent.PriceUor.Equal(testUOR(25)))
	require.NotZero(t, agent.CreatedAt)
	require.Equal(t, agent.CreatedAt, agent.UpdatedAt)

	nextID, err := f.keeper.NextAgentID.Get(f.ctx)
	require.NoError(t, err)
	require.Equal(t, uint64(2), nextID)
}

func TestMsgRegisterAgentCanonicalizesBech32Owner(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	canonicalCreator := testAddress(t, 1)

	resp, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		// 全大写 Bech32 是合法编码且对应同一账户；链上 owner 必须统一落为 codec 生成的 canonical 小写形式。
		Creator:   strings.ToUpper(canonicalCreator),
		Name:      "Canonical Agent",
		AgentType: "text",
		PriceUor:  testUOR(25),
	})

	require.NoError(t, err)
	agent, err := f.keeper.GetAgent(f.ctx, resp.AgentId)
	require.NoError(t, err)
	require.Equal(t, canonicalCreator, agent.Owner)
}

func TestMsgRegisterAgentRejectsNonEVMAddressLength(t *testing.T) {
	for _, length := range []int{19, 21} {
		t.Run(fmt.Sprintf("%d bytes", length), func(t *testing.T) {
			f := initFixture(t)
			ms := keeper.NewMsgServerImpl(f.keeper)

			_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
				BillingMode: types.AgentBillingModeFixed,
				// Cosmos Bech32 codec 可以解码变长 bytes，但 Registry owner 会进入 EVM address 与付款语义，必须精确为 20 bytes。
				Creator:   testAddressWithLength(t, byte(length), length),
				Name:      "Invalid Address Length Agent",
				AgentType: "text",
				PriceUor:  testUOR(25),
			})

			require.ErrorContains(t, err, "20 bytes")
			require.True(t, types.ErrInvalidRequest.Is(err), "non-EVM creator should be invalid: %v", err)
			_, agentErr := f.keeper.GetAgent(f.ctx, 1)
			require.ErrorIs(t, agentErr, types.ErrAgentNotFound)
		})
	}
}

func TestMsgRegisterAgentRejectsZeroCreator(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		// 零地址具有合法 Origins Bech32 校验和，但没有可签名账户，不能成为 Agent owner 或后续收款人。
		Creator:   testAddress(t, 0),
		Name:      "Zero Owner Agent",
		AgentType: "text",
		PriceUor:  testUOR(25),
	})

	require.ErrorContains(t, err, "zero")
	require.True(t, types.ErrInvalidRequest.Is(err), "zero creator should be invalid request: %v", err)
	_, agentErr := f.keeper.GetAgent(f.ctx, 1)
	require.ErrorIs(t, agentErr, types.ErrAgentNotFound)
}

func TestMsgRegisterAgentRejectsInvalidUTF8Fields(t *testing.T) {
	invalidUTF8 := string([]byte{0xff})
	for _, tc := range []struct {
		name   string
		mutate func(*types.MsgRegisterAgent)
	}{
		{name: "name", mutate: func(msg *types.MsgRegisterAgent) { msg.Name = invalidUTF8 }},
		{name: "summary", mutate: func(msg *types.MsgRegisterAgent) { msg.Summary = invalidUTF8 }},
		{name: "agent type", mutate: func(msg *types.MsgRegisterAgent) { msg.AgentType = invalidUTF8 }},
		{name: "cover uri", mutate: func(msg *types.MsgRegisterAgent) { msg.CoverUri = invalidUTF8 }},
		{name: "metadata uri", mutate: func(msg *types.MsgRegisterAgent) { msg.MetadataUri = invalidUTF8 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := initFixture(t)
			ms := keeper.NewMsgServerImpl(f.keeper)
			msg := &types.MsgRegisterAgent{
				BillingMode: types.AgentBillingModeFixed,
				Creator:     testAddress(t, 1),
				Name:        "UTF-8 Agent",
				Summary:     "valid summary",
				AgentType:   "text",
				CoverUri:    "ipfs://valid-cover",
				PriceUor:    testUOR(25),
				MetadataUri: "ipfs://valid-metadata",
			}
			// EVM ABI string 可携带非法 UTF-8 bytes；目录文本和 URI 必须在共识入口拒绝，避免 JSON 查询替换字节后改变链上值。
			tc.mutate(msg)

			_, err := ms.RegisterAgent(f.ctx, msg)

			require.ErrorContains(t, err, "UTF-8")
			require.True(t, types.ErrInvalidRequest.Is(err), "invalid UTF-8 should be invalid request: %v", err)
			_, agentErr := f.keeper.GetAgent(f.ctx, 1)
			require.ErrorIs(t, agentErr, types.ErrAgentNotFound)
		})
	}
}

func TestMsgUpdateAgentRejectsInvalidUTF8URIsWithoutMutation(t *testing.T) {
	invalidUTF8 := string([]byte{0xff})
	for _, tc := range []struct {
		name   string
		mutate func(*types.MsgUpdateAgent)
	}{
		{name: "cover uri", mutate: func(msg *types.MsgUpdateAgent) { msg.CoverUri = invalidUTF8 }},
		{name: "metadata uri", mutate: func(msg *types.MsgUpdateAgent) { msg.MetadataUri = invalidUTF8 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := initFixture(t)
			ms := keeper.NewMsgServerImpl(f.keeper)
			owner := testAddress(t, 1)
			registered, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
				BillingMode: types.AgentBillingModeFixed,
				Creator:     owner, Name: "Original Agent", AgentType: "text", CoverUri: "ipfs://old-cover", PriceUor: testUOR(25), MetadataUri: "ipfs://old-metadata",
			})
			require.NoError(t, err)
			msg := &types.MsgUpdateAgent{
				BillingMode: types.AgentBillingModeFixed,
				Creator:     owner, AgentId: registered.AgentId, Name: "Updated Agent", CoverUri: "ipfs://new-cover", PriceUor: testUOR(30), MetadataUri: "ipfs://new-metadata", Status: types.RegistryStatusActive,
			}
			tc.mutate(msg)

			_, err = ms.UpdateAgent(f.ctx, msg)

			require.ErrorContains(t, err, "UTF-8")
			agent, getErr := f.keeper.GetAgent(f.ctx, registered.AgentId)
			require.NoError(t, getErr)
			// URI 校验必须发生在任何状态写入前，失败更新不能部分改名或改价。
			require.Equal(t, "Original Agent", agent.Name)
			require.Equal(t, "ipfs://old-cover", agent.CoverUri)
			require.Equal(t, "ipfs://old-metadata", agent.MetadataUri)
			require.True(t, agent.PriceUor.Equal(testUOR(25)))
		})
	}
}

func TestMsgAgentTreatsFormerExecutorAsOrdinaryOwner(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	owner := formerRunExecutorTestAddress(t)

	registered, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     owner,
		Name:        "Former Executor Agent",
		AgentType:   "text",
		PriceUor:    testUOR(25),
	})
	require.NoError(t, err)

	_, err = ms.UpdateAgent(f.ctx, &types.MsgUpdateAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     owner,
		AgentId:     registered.AgentId,
		Name:        "Former Executor Agent Updated",
		PriceUor:    testUOR(30),
		Status:      types.RegistryStatusActive,
	})
	require.NoError(t, err)
	agent, err := f.keeper.GetAgent(f.ctx, registered.AgentId)
	require.NoError(t, err)
	require.Equal(t, owner, agent.Owner)
	require.Equal(t, "Former Executor Agent Updated", agent.Name)
}

func TestMsgRegisterAgentSupportsTokenBilling(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)

	resp, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		Creator:   creator,
		Name:      "GPT 5.5 Agent",
		Summary:   "按 input/output token 计费的官方文本 Agent",
		AgentType: "gpt-5.5",
		CoverUri:  "ipfs://gpt55-cover",
		// token 模式没有按次固定价；所有业务费用都来自基础费与 input/output token 费率。
		PriceUor:           testUOR(0),
		MetadataUri:        "ipfs://gpt55-meta",
		BillingMode:        types.AgentBillingModeToken,
		BaseUor:            testUOR(1),
		InputTokenRateUor:  testUOR(1),
		OutputTokenRateUor: testUOR(2),
		TokenRateUnit:      1000,
	})
	require.NoError(t, err)

	agent, err := f.keeper.GetAgent(f.ctx, resp.AgentId)
	require.NoError(t, err)
	require.Equal(t, types.AgentBillingModeToken, agent.BillingMode)
	require.True(t, agent.PriceUor.IsZero())
	require.True(t, agent.BaseUor.Equal(testUOR(1)))
	require.True(t, agent.InputTokenRateUor.Equal(testUOR(1)))
	require.True(t, agent.OutputTokenRateUor.Equal(testUOR(2)))
	require.Equal(t, uint64(1000), agent.TokenRateUnit)
}

func TestMsgRegisterAgentRejectsIDOverflow(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	require.NoError(t, f.keeper.NextAgentID.Set(f.ctx, math.MaxUint64))

	_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     testAddress(t, 1),
		Name:        "Overflow Agent",
		AgentType:   "text",
		PriceUor:    testUOR(1),
	})
	require.ErrorContains(t, err, "overflow")

	nextID, getErr := f.keeper.NextAgentID.Get(f.ctx)
	require.NoError(t, getErr)
	require.Equal(t, uint64(math.MaxUint64), nextID)
}

func TestMsgRegisterAgentRejectsCorruptedNextAgentID(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	// next_agent_id 损坏时不能回退到 1，否则节点可能覆盖已有 Agent 或产生重复事件。
	sdk.UnwrapSDKContext(f.ctx).KVStore(f.storeKey).Set(types.NextAgentIDKey.Bytes(), []byte("bad-next-agent-id"))

	_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     testAddress(t, 1),
		Name:        "Corrupted Sequence Agent",
		AgentType:   "text",
		PriceUor:    testUOR(1),
	})

	require.Error(t, err)
	_, agentErr := f.keeper.GetAgent(f.ctx, 1)
	require.ErrorIs(t, agentErr, types.ErrAgentNotFound)
}

func TestMsgRegisterAgentRejectsMissingNextAgentID(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	require.NoError(t, f.keeper.NextAgentID.Remove(f.ctx))

	_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     testAddress(t, 1),
		Name:        "Missing Sequence Agent",
		AgentType:   "text",
		PriceUor:    testUOR(1),
	})

	// 允许重置链后，next_agent_id 是 Genesis 必需状态；
	// 交易路径不能再扫描 Agents 主表自动补号，否则历史规模会直接放大共识执行成本。
	require.ErrorContains(t, err, "next_agent_id")
	require.True(t, types.ErrInternal.Is(err), "missing next_agent_id should use Registry internal error: %v", err)
	_, agentErr := f.keeper.GetAgent(f.ctx, 1)
	require.ErrorIs(t, agentErr, types.ErrAgentNotFound)
}

func TestMsgRegisterAgentRejectsStaleNextAgentIDBeforeOverwrite(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	existingOwner := testAddress(t, 7)
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     4,
		Owner:       existingOwner,
		Name:        "Existing Agent",
		AgentType:   "text",
		PriceUor:    testUOR(25),
		Status:      types.RegistryStatusActive,
		CreatedAt:   100,
		UpdatedAt:   100,
	}))
	// next_agent_id 显式落后于现有最大 Agent 主键时，注册会覆盖已有目录项；
	// Registry 是 Run 扣费目标来源，因此必须把序列落后视为链上内部状态损坏。
	require.NoError(t, f.keeper.NextAgentID.Set(f.ctx, 4))

	_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     testAddress(t, 1),
		Name:        "New Agent",
		AgentType:   "vision",
		PriceUor:    testUOR(30),
	})

	require.ErrorContains(t, err, "next_agent_id")
	require.True(t, types.ErrInternal.Is(err), "stale next_agent_id should use Registry internal error: %v", err)
	agent, agentErr := f.keeper.GetAgent(f.ctx, 4)
	require.NoError(t, agentErr)
	require.Equal(t, existingOwner, agent.Owner)
	require.Equal(t, "Existing Agent", agent.Name)
	nextID, nextErr := f.keeper.NextAgentID.Get(f.ctx)
	require.NoError(t, nextErr)
	require.Equal(t, uint64(4), nextID)
}

func TestMsgRegisterAgentRejectsInvalidInput(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     testAddress(t, 1),
		Name:        "",
		AgentType:   "text",
		PriceUor:    testUOR(25),
	})
	require.ErrorContains(t, err, "name")

	_, err = ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     testAddress(t, 1),
		Name:        "Free Agent",
		AgentType:   "text",
		PriceUor:    testUOR(0),
	})
	require.ErrorContains(t, err, "price_uor")

	_, err = ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		Creator:     testAddress(t, 1),
		Name:        "Broken Token Agent",
		AgentType:   "text",
		PriceUor:    testUOR(3),
		BillingMode: types.AgentBillingModeToken,
		BaseUor:     testUOR(1),
	})
	require.ErrorContains(t, err, "token")

	_, err = ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     testAddress(t, 1),
		Name:        "Unclassified Agent",
		// agent_type 用于目录分类和前端筛选，注册入口不能写入空分类。
		AgentType: " \t ",
		PriceUor:  testUOR(25),
	})
	require.ErrorContains(t, err, "agent_type")
}

func TestMsgRegisterAgentRejectsInvalidStoredParamsBeforeWritingAgent(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	params := types.DefaultParams()
	params.MaxAgentNameLength = 0
	require.NoError(t, f.keeper.Params.Set(f.ctx, params))

	_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     testAddress(t, 1),
		Name:        "Valid Agent Name",
		AgentType:   "text",
		PriceUor:    testUOR(25),
	})

	// Params 可能来自旧链状态或错误迁移；交易入口必须先拒绝坏 Params，不能继续写入 Agent。
	require.ErrorContains(t, err, "max_agent_name_length")
	require.True(t, types.ErrInternal.Is(err), "invalid stored params should use Registry internal error: %v", err)
	_, agentErr := f.keeper.GetAgent(f.ctx, 1)
	require.ErrorIs(t, agentErr, types.ErrAgentNotFound)
}

func TestMsgRegisterAgentRejectsMissingParamsAsInternalBeforeWritingAgent(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	// Params 缺失是链状态初始化/迁移问题，注册入口不能把底层 storage 错误当成用户字段错误。
	require.NoError(t, f.keeper.Params.Remove(f.ctx))

	_, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     testAddress(t, 1),
		Name:        "Valid Agent Name",
		AgentType:   "text",
		PriceUor:    testUOR(25),
	})

	require.Error(t, err)
	require.True(t, types.ErrInternal.Is(err), "missing params should use Registry internal error: %v", err)
	_, agentErr := f.keeper.GetAgent(f.ctx, 1)
	require.ErrorIs(t, agentErr, types.ErrAgentNotFound)
}

func TestMsgRegisterAgentRejectsNilMessageBeforeLoadingParams(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)

	// nil 注册消息应在读取 Params 前被拒绝；否则坏链状态会把请求格式错误伪装成内部错误。
	require.NoError(t, f.keeper.Params.Remove(f.ctx))

	_, err := ms.RegisterAgent(f.ctx, nil)

	require.ErrorContains(t, err, "message cannot be nil")
	require.True(t, types.ErrInvalidRequest.Is(err), "nil message should use Registry invalid request error: %v", err)
	require.False(t, types.ErrInternal.Is(err), "nil message must not be hidden behind missing Params")
}

func TestMsgUpdateAgent(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	creator := testAddress(t, 1)

	resp, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     creator,
		Name:        "Visionary X",
		Summary:     "旧简介",
		AgentType:   "vision",
		CoverUri:    "ipfs://old-cover",
		PriceUor:    testUOR(25),
		MetadataUri: "ipfs://old-meta",
	})
	require.NoError(t, err)

	_, err = ms.UpdateAgent(f.ctx, &types.MsgUpdateAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     creator,
		AgentId:     resp.AgentId,
		Name:        "Visionary X Pro",
		Summary:     "新简介",
		CoverUri:    "ipfs://new-cover",
		PriceUor:    testUOR(30),
		Status:      types.RegistryStatusPaused,
		MetadataUri: "ipfs://new-meta",
	})
	require.NoError(t, err)

	agent, err := f.keeper.GetAgent(f.ctx, resp.AgentId)
	require.NoError(t, err)
	require.Equal(t, "Visionary X Pro", agent.Name)
	require.Equal(t, "vision", agent.AgentType)
	require.Equal(t, "ipfs://new-cover", agent.CoverUri)
	require.True(t, agent.PriceUor.Equal(testUOR(30)))
	require.Equal(t, types.RegistryStatusPaused, agent.Status)
	require.Equal(t, "ipfs://new-meta", agent.MetadataUri)
	require.GreaterOrEqual(t, agent.UpdatedAt, agent.CreatedAt)
}

func TestMsgUpdateAgentAuthorizesEquivalentBech32Case(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	canonicalOwner := testAddress(t, 1)

	// 模拟旧 genesis 保存的大写 owner；新的 EVM caller 会生成 canonical 小写 creator，权限比较必须基于地址 bytes。
	require.NoError(t, f.keeper.SetAgent(f.ctx, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1,
		Owner:       strings.ToUpper(canonicalOwner),
		Name:        "Legacy Agent",
		AgentType:   "text",
		PriceUor:    testUOR(25),
		Status:      types.RegistryStatusActive,
	}))

	_, err := ms.UpdateAgent(f.ctx, &types.MsgUpdateAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     canonicalOwner,
		AgentId:     1,
		Name:        "Updated Legacy Agent",
		PriceUor:    testUOR(30),
		Status:      types.RegistryStatusActive,
	})

	require.NoError(t, err)
	agent, err := f.keeper.GetAgent(f.ctx, 1)
	require.NoError(t, err)
	require.Equal(t, "Updated Legacy Agent", agent.Name)
}

func TestMsgUpdateAgentRequiresOwnerAndValidStatus(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	owner := testAddress(t, 1)

	resp, err := ms.RegisterAgent(f.ctx, &types.MsgRegisterAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     owner,
		Name:        "Visionary X",
		AgentType:   "vision",
		PriceUor:    testUOR(25),
	})
	require.NoError(t, err)

	_, err = ms.UpdateAgent(f.ctx, &types.MsgUpdateAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     testAddress(t, 2),
		AgentId:     resp.AgentId,
		Name:        "Hacked",
		PriceUor:    testUOR(30),
		Status:      types.RegistryStatusActive,
	})
	require.ErrorContains(t, err, "owner")

	_, err = ms.UpdateAgent(f.ctx, &types.MsgUpdateAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     owner,
		AgentId:     resp.AgentId,
		Name:        "Visionary X",
		PriceUor:    testUOR(30),
		Status:      "archived",
	})
	require.ErrorContains(t, err, "status")
}

func TestMsgUpdateAgentRejectsMismatchedStoredAgentIDAsInternal(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	owner := testAddress(t, 1)
	require.NoError(t, f.keeper.Agents.Set(f.ctx, 1, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     2,
		Owner:       owner,
		Name:        "Corrupted Agent",
		AgentType:   "text",
		PriceUor:    testUOR(25),
		Status:      types.RegistryStatusActive,
	}))

	_, err := ms.UpdateAgent(f.ctx, &types.MsgUpdateAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     owner,
		AgentId:     1,
		Name:        "Should Not Move",
		PriceUor:    testUOR(30),
		Status:      types.RegistryStatusActive,
	})

	require.ErrorContains(t, err, "agent_id")
	// Agents 表 key 和 value.AgentId 不一致会让更新读 key=1、写 key=2，必须按 Registry 内部状态损坏处理。
	require.True(t, types.ErrInternal.Is(err), "mismatched stored agent id should use Registry internal error: %v", err)
	require.False(t, types.ErrUnauthorized.Is(err), "mismatched stored agent id must not be reported as permission failure")
	_, agentErr := f.keeper.GetAgent(f.ctx, 2)
	require.ErrorIs(t, agentErr, types.ErrAgentNotFound)
}

func TestMsgUpdateAgentRejectsInvalidStoredOwnerAsInternal(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	require.NoError(t, f.keeper.Agents.Set(f.ctx, 1, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1,
		Owner:       "not-a-valid-owner",
		Name:        "Corrupted Agent",
		AgentType:   "text",
		PriceUor:    testUOR(25),
		Status:      types.RegistryStatusActive,
	}))

	_, err := ms.UpdateAgent(f.ctx, &types.MsgUpdateAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     testAddress(t, 1),
		AgentId:     1,
		Name:        "Should Not Repair Owner",
		PriceUor:    testUOR(30),
		Status:      types.RegistryStatusActive,
	})

	require.ErrorContains(t, err, "agent owner")
	// agent.owner 是权限判断锚点，坏存量 owner 不是调用者换一个签名地址就能解决的问题。
	require.True(t, types.ErrInternal.Is(err), "invalid stored agent owner should use Registry internal error: %v", err)
	require.False(t, types.ErrUnauthorized.Is(err), "invalid stored agent owner must not be reported as permission failure")
	stored, getErr := f.keeper.Agents.Get(f.ctx, 1)
	require.NoError(t, getErr)
	require.Equal(t, "not-a-valid-owner", stored.Owner)
	require.Equal(t, "Corrupted Agent", stored.Name)
}

func TestMsgUpdateAgentRejectsInvalidStoredAgentTypeAsInternal(t *testing.T) {
	f := initFixture(t)
	ms := keeper.NewMsgServerImpl(f.keeper)
	owner := testAddress(t, 1)
	require.NoError(t, f.keeper.Agents.Set(f.ctx, 1, types.Agent{
		BillingMode: types.AgentBillingModeFixed,
		AgentId:     1,
		Owner:       owner,
		Name:        "Corrupted Agent",
		// agent_type 是不可变分类字段，更新入口不能把空分类的存量 Agent 顺手写回成“正常状态”。
		AgentType: " ",
		PriceUor:  testUOR(25),
		Status:    types.RegistryStatusActive,
	}))

	_, err := ms.UpdateAgent(f.ctx, &types.MsgUpdateAgent{
		BillingMode: types.AgentBillingModeFixed,
		Creator:     owner,
		AgentId:     1,
		Name:        "Should Not Preserve Broken Type",
		PriceUor:    testUOR(30),
		Status:      types.RegistryStatusActive,
	})

	require.ErrorContains(t, err, "agent_type")
	require.True(t, types.ErrInternal.Is(err), "invalid stored agent_type should use Registry internal error: %v", err)
	stored, getErr := f.keeper.Agents.Get(f.ctx, 1)
	require.NoError(t, getErr)
	require.Equal(t, "Corrupted Agent", stored.Name)
	require.Equal(t, " ", stored.AgentType)
	require.True(t, stored.PriceUor.Equal(testUOR(25)))
}
