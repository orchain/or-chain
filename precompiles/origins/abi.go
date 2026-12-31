package origins

import (
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
)

const (
	// ABI JSON 是 EVM 侧公开接口的最小合约描述。
	// 本项目不额外部署 Solidity 合约，前端可用这些 ABI 直接调用固定 precompile 地址。
	RegistryABIJSON = `[
			{"type":"function","name":"registerAgent","inputs":[{"name":"name","type":"string"},{"name":"summary","type":"string"},{"name":"agentType","type":"string"},{"name":"coverUri","type":"string"},{"name":"priceUor","type":"uint256"},{"name":"metadataUri","type":"string"},{"name":"billingMode","type":"string"},{"name":"baseUor","type":"uint256"},{"name":"inputTokenRateUor","type":"uint256"},{"name":"outputTokenRateUor","type":"uint256"},{"name":"tokenRateUnit","type":"uint64"}],"outputs":[{"name":"agentId","type":"uint64"}],"stateMutability":"nonpayable"},
			{"type":"function","name":"updateAgent","inputs":[{"name":"agentId","type":"uint64"},{"name":"name","type":"string"},{"name":"summary","type":"string"},{"name":"coverUri","type":"string"},{"name":"priceUor","type":"uint256"},{"name":"status","type":"string"},{"name":"metadataUri","type":"string"},{"name":"billingMode","type":"string"},{"name":"baseUor","type":"uint256"},{"name":"inputTokenRateUor","type":"uint256"},{"name":"outputTokenRateUor","type":"uint256"},{"name":"tokenRateUnit","type":"uint64"}],"outputs":[{"name":"success","type":"bool"}],"stateMutability":"nonpayable"},
		{"type":"function","name":"registerWorkflow","inputs":[{"name":"name","type":"string"},{"name":"summary","type":"string"},{"name":"priceUor","type":"uint256"},{"name":"stepCount","type":"uint32"},{"name":"metadataUri","type":"string"}],"outputs":[{"name":"workflowId","type":"uint64"}],"stateMutability":"nonpayable"},
		{"type":"function","name":"updateWorkflow","inputs":[{"name":"workflowId","type":"uint64"},{"name":"name","type":"string"},{"name":"summary","type":"string"},{"name":"priceUor","type":"uint256"},{"name":"stepCount","type":"uint32"},{"name":"status","type":"string"},{"name":"metadataUri","type":"string"}],"outputs":[{"name":"success","type":"bool"}],"stateMutability":"nonpayable"},
		{"type":"event","name":"AgentRegistered","inputs":[{"name":"creator","type":"address","indexed":true},{"name":"agentId","type":"uint64","indexed":true}],"anonymous":false},
		{"type":"event","name":"AgentUpdated","inputs":[{"name":"creator","type":"address","indexed":true},{"name":"agentId","type":"uint64","indexed":true},{"name":"status","type":"string","indexed":false}],"anonymous":false},
		{"type":"event","name":"WorkflowRegistered","inputs":[{"name":"creator","type":"address","indexed":true},{"name":"workflowId","type":"uint64","indexed":true}],"anonymous":false},
		{"type":"event","name":"WorkflowUpdated","inputs":[{"name":"creator","type":"address","indexed":true},{"name":"workflowId","type":"uint64","indexed":true},{"name":"status","type":"string","indexed":false}],"anonymous":false}
	]`

	RunABIJSON = `[
			{"type":"function","name":"createRunAuthorization","inputs":[{"name":"spendLimitUor","type":"uint256"},{"name":"expiresAt","type":"uint64"},{"name":"allowPlatformRunCreation","type":"bool"}],"outputs":[{"name":"authorizationId","type":"uint64"}],"stateMutability":"nonpayable"},
			{"type":"function","name":"updateRunAuthorization","inputs":[{"name":"authorizationId","type":"uint64"},{"name":"spendLimitUor","type":"uint256"},{"name":"expiresAt","type":"uint64"}],"outputs":[{"name":"success","type":"bool"}],"stateMutability":"nonpayable"},
			{"type":"function","name":"setPlatformRunCreation","inputs":[{"name":"authorizationId","type":"uint64"},{"name":"allowed","type":"bool"}],"outputs":[{"name":"success","type":"bool"}],"stateMutability":"nonpayable"},
			{"type":"function","name":"revokeRunAuthorization","inputs":[{"name":"authorizationId","type":"uint64"}],"outputs":[{"name":"success","type":"bool"}],"stateMutability":"nonpayable"},
			{"type":"function","name":"createAgentRun","inputs":[{"name":"agentId","type":"uint64"},{"name":"inputHash","type":"bytes32"},{"name":"inputUri","type":"string"}],"outputs":[{"name":"runId","type":"uint64"}],"stateMutability":"nonpayable"},
			{"type":"function","name":"createAgentRunFor","inputs":[{"name":"user","type":"address"},{"name":"agentId","type":"uint64"},{"name":"inputHash","type":"bytes32"},{"name":"inputUri","type":"string"}],"outputs":[{"name":"runId","type":"uint64"}],"stateMutability":"nonpayable"},
			{"type":"function","name":"createWorkflowRun","inputs":[{"name":"workflowId","type":"uint64"},{"name":"inputHash","type":"bytes32"},{"name":"inputUri","type":"string"}],"outputs":[{"name":"runId","type":"uint64"}],"stateMutability":"nonpayable"},
			{"type":"function","name":"updateRunStatus","inputs":[{"name":"runId","type":"uint64"},{"name":"status","type":"string"}],"outputs":[{"name":"success","type":"bool"}],"stateMutability":"nonpayable"},
			{"type":"function","name":"recordRunUsage","inputs":[{"name":"runId","type":"uint64"},{"name":"usageSequence","type":"uint64"},{"name":"cumulativeInputTokens","type":"uint64"},{"name":"cumulativeOutputTokens","type":"uint64"},{"name":"resultHash","type":"bytes32"}],"outputs":[{"name":"success","type":"bool"}],"stateMutability":"nonpayable"},
			{"type":"function","name":"completeRunResult","inputs":[{"name":"runId","type":"uint64"},{"name":"resultUri","type":"string"},{"name":"resultHash","type":"bytes32"},{"name":"usageSequence","type":"uint64"},{"name":"cumulativeInputTokens","type":"uint64"},{"name":"cumulativeOutputTokens","type":"uint64"}],"outputs":[{"name":"success","type":"bool"}],"stateMutability":"nonpayable"},
			{"type":"event","name":"RunAuthorizationCreated","inputs":[{"name":"owner","type":"address","indexed":true},{"name":"authorizationId","type":"uint64","indexed":true},{"name":"spendLimitUor","type":"uint256","indexed":false},{"name":"expiresAt","type":"uint64","indexed":false}],"anonymous":false},
			{"type":"event","name":"RunAuthorizationUpdated","inputs":[{"name":"owner","type":"address","indexed":true},{"name":"authorizationId","type":"uint64","indexed":true},{"name":"spendLimitUor","type":"uint256","indexed":false},{"name":"expiresAt","type":"uint64","indexed":false}],"anonymous":false},
			{"type":"event","name":"PlatformRunCreationUpdated","inputs":[{"name":"owner","type":"address","indexed":true},{"name":"authorizationId","type":"uint64","indexed":true},{"name":"allowed","type":"bool","indexed":false}],"anonymous":false},
			{"type":"event","name":"RunAuthorizationRevoked","inputs":[{"name":"owner","type":"address","indexed":true},{"name":"authorizationId","type":"uint64","indexed":true},{"name":"revokedAt","type":"uint64","indexed":false}],"anonymous":false},
			{"type":"event","name":"RunCreated","inputs":[{"name":"creator","type":"address","indexed":true},{"name":"payee","type":"address","indexed":true},{"name":"runId","type":"uint64","indexed":true},{"name":"authorizationId","type":"uint64","indexed":false},{"name":"targetId","type":"uint64","indexed":false},{"name":"runType","type":"string","indexed":false},{"name":"priceUor","type":"uint256","indexed":false},{"name":"billingMode","type":"string","indexed":false},{"name":"baseUor","type":"uint256","indexed":false},{"name":"inputTokenRateUor","type":"uint256","indexed":false},{"name":"outputTokenRateUor","type":"uint256","indexed":false},{"name":"tokenRateUnit","type":"uint64","indexed":false}],"anonymous":false},
			{"type":"event","name":"RunStatusUpdated","inputs":[{"name":"operator","type":"address","indexed":true},{"name":"runId","type":"uint64","indexed":true},{"name":"status","type":"string","indexed":false}],"anonymous":false},
			{"type":"event","name":"RunUsageCharged","inputs":[{"name":"owner","type":"address","indexed":true},{"name":"payee","type":"address","indexed":true},{"name":"runId","type":"uint64","indexed":true},{"name":"authorizationId","type":"uint64","indexed":false},{"name":"usageSequence","type":"uint64","indexed":false},{"name":"chargedUor","type":"uint256","indexed":false},{"name":"runChargedUor","type":"uint256","indexed":false},{"name":"authorizationSpentUor","type":"uint256","indexed":false},{"name":"cumulativeInputTokens","type":"uint64","indexed":false},{"name":"cumulativeOutputTokens","type":"uint64","indexed":false}],"anonymous":false}
		]`

	ResourceABIJSON = `[
		{"type":"function","name":"registerResource","inputs":[{"name":"name","type":"string"},{"name":"region","type":"string"},{"name":"specSummary","type":"string"},{"name":"payoutAddress","type":"address"},{"name":"monthlyPriceUor","type":"uint256"},{"name":"yearlyPriceUor","type":"uint256"},{"name":"capacitySlots","type":"uint32"}],"outputs":[{"name":"resourceId","type":"uint64"}],"stateMutability":"nonpayable"},
		{"type":"function","name":"updateResource","inputs":[{"name":"resourceId","type":"uint64"},{"name":"name","type":"string"},{"name":"region","type":"string"},{"name":"specSummary","type":"string"},{"name":"payoutAddress","type":"address"},{"name":"monthlyPriceUor","type":"uint256"},{"name":"yearlyPriceUor","type":"uint256"},{"name":"status","type":"string"},{"name":"capacitySlots","type":"uint32"}],"outputs":[{"name":"success","type":"bool"}],"stateMutability":"nonpayable"},
		{"type":"function","name":"createLease","inputs":[{"name":"resourceId","type":"uint64"},{"name":"lessee","type":"address"},{"name":"billingPeriod","type":"string"},{"name":"periodCount","type":"uint32"}],"outputs":[{"name":"leaseId","type":"uint64"}],"stateMutability":"nonpayable"},
		{"type":"function","name":"activateLease","inputs":[{"name":"leaseId","type":"uint64"}],"outputs":[{"name":"success","type":"bool"}],"stateMutability":"nonpayable"},
		{"type":"function","name":"cancelLease","inputs":[{"name":"leaseId","type":"uint64"}],"outputs":[{"name":"success","type":"bool"}],"stateMutability":"nonpayable"},
		{"type":"function","name":"terminateLease","inputs":[{"name":"leaseId","type":"uint64"},{"name":"reason","type":"string"}],"outputs":[{"name":"success","type":"bool"}],"stateMutability":"nonpayable"},
		{"type":"event","name":"ResourceRegistered","inputs":[{"name":"creator","type":"address","indexed":true},{"name":"resourceId","type":"uint64","indexed":true}],"anonymous":false},
		{"type":"event","name":"ResourceUpdated","inputs":[{"name":"creator","type":"address","indexed":true},{"name":"resourceId","type":"uint64","indexed":true},{"name":"status","type":"string","indexed":false}],"anonymous":false},
		{"type":"event","name":"LeaseCreated","inputs":[{"name":"creator","type":"address","indexed":true},{"name":"leaseId","type":"uint64","indexed":true},{"name":"resourceId","type":"uint64","indexed":true},{"name":"billingPeriod","type":"string","indexed":false},{"name":"periodCount","type":"uint32","indexed":false},{"name":"totalPriceUor","type":"uint256","indexed":false},{"name":"activationDeadline","type":"uint64","indexed":false}],"anonymous":false},
		{"type":"event","name":"LeaseActivated","inputs":[{"name":"operator","type":"address","indexed":true},{"name":"leaseId","type":"uint64","indexed":true},{"name":"payee","type":"address","indexed":false},{"name":"paidOutUor","type":"uint256","indexed":false},{"name":"startAt","type":"uint64","indexed":false},{"name":"endAt","type":"uint64","indexed":false}],"anonymous":false},
		{"type":"event","name":"LeaseCancelled","inputs":[{"name":"lessee","type":"address","indexed":true},{"name":"leaseId","type":"uint64","indexed":true},{"name":"reason","type":"string","indexed":false},{"name":"refundedUor","type":"uint256","indexed":false}],"anonymous":false},
		{"type":"event","name":"LeaseTerminated","inputs":[{"name":"operator","type":"address","indexed":true},{"name":"leaseId","type":"uint64","indexed":true},{"name":"reason","type":"string","indexed":false},{"name":"paidOutUor","type":"uint256","indexed":false},{"name":"refundedUor","type":"uint256","indexed":false}],"anonymous":false}
	]`
)

func mustParseABI(raw string) abi.ABI {
	// ABI 是启动期常量，解析失败代表代码或生成物损坏，直接 panic 比运行时延迟报错更容易定位。
	parsed, err := abi.JSON(strings.NewReader(raw))
	if err != nil {
		panic(err)
	}
	return parsed
}

var (
	RegistryABI = mustParseABI(RegistryABIJSON)
	RunABI      = mustParseABI(RunABIJSON)
	ResourceABI = mustParseABI(ResourceABIJSON)
)
