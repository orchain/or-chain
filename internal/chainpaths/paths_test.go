package chainpaths

import "testing"

// TestFixedQueryPaths 锁定后端和索引器直接使用的集合查询路径。
// 如果根命名空间、模块名或版本段被误改，本测试会在请求真正发往链节点前暴露协议漂移。
func TestFixedQueryPaths(t *testing.T) {
	t.Parallel()

	testCases := []struct {
		name string
		got  string
		want string
	}{
		{name: "registry v1 root", got: RegistryV1, want: "/origins/registry/v1"},
		{name: "registry params", got: RegistryParams, want: "/origins/registry/v1/params"},
		{name: "registry agents", got: RegistryAgents, want: "/origins/registry/v1/agents"},
		{name: "registry workflows", got: RegistryWorkflows, want: "/origins/registry/v1/workflows"},
		{name: "resource v1 root", got: ResourceV1, want: "/origins/resource/v1"},
		{name: "resource params", got: ResourceParams, want: "/origins/resource/v1/params"},
		{name: "resource resources", got: ResourceResources, want: "/origins/resource/v1/resources"},
		{name: "resource leases", got: ResourceLeases, want: "/origins/resource/v1/leases"},
		{name: "run v1 root", got: RunV1, want: "/origins/run/v1"},
		{name: "run params", got: RunParams, want: "/origins/run/v1/params"},
		{name: "run recent runs", got: RunRecentRuns, want: "/origins/run/v1/recent-runs"},
		{name: "run authorizations", got: RunAuthorizations, want: "/origins/run/v1/authorizations"},
		{name: "run usage charges", got: RunUsageCharges, want: "/origins/run/v1/charges"},
	}

	for _, testCase := range testCases {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			if testCase.got != testCase.want {
				t.Fatalf("查询路径不匹配：got %q, want %q", testCase.got, testCase.want)
			}
		})
	}
}

// TestDynamicQueryPaths 使用手工推导的完整 URL 路径验证每种动态路径。
// 测试不复用生产常量计算 want，确保根路径、资源名或参数顺序任一出错都能被独立发现。
func TestDynamicQueryPaths(t *testing.T) {
	t.Parallel()

	const (
		owner    = "origins1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqnrql8a"
		operator = "origins1llllllllllllllllllllllllllllllll7c2es"
	)
	testCases := []struct {
		name string
		got  string
		want string
	}{
		{
			name: "registry agent",
			got:  RegistryAgent("17"),
			want: "/origins/registry/v1/agents/17",
		},
		{
			name: "registry agents by owner",
			got:  RegistryAgentsByOwner(owner),
			want: "/origins/registry/v1/owners/" + owner + "/agents",
		},
		{
			name: "registry workflow",
			got:  RegistryWorkflow("23"),
			want: "/origins/registry/v1/workflows/23",
		},
		{
			name: "registry workflows by owner",
			got:  RegistryWorkflowsByOwner(owner),
			want: "/origins/registry/v1/owners/" + owner + "/workflows",
		},
		{
			name: "resource",
			got:  Resource("31"),
			want: "/origins/resource/v1/resources/31",
		},
		{
			name: "lease",
			got:  Lease("47"),
			want: "/origins/resource/v1/leases/47",
		},
		{
			name: "run",
			got:  Run("59"),
			want: "/origins/run/v1/runs/59",
		},
		{
			name: "runs by creator",
			got:  RunsByCreator(owner),
			want: "/origins/run/v1/creators/" + owner + "/runs",
		},
		{
			name: "runs by agent target",
			got:  RunsByTarget("agent", "61"),
			want: "/origins/run/v1/targets/agent/61/runs",
		},
		{
			name: "runs by operator",
			got:  RunsByOperator(operator),
			want: "/origins/run/v1/operators/" + operator + "/runs",
		},
		{
			name: "run authorization by owner",
			got:  RunAuthorizationByOwner(owner),
			want: "/origins/run/v1/owners/" + owner + "/authorization",
		},
		{
			name: "run authorization",
			got:  RunAuthorization("71"),
			want: "/origins/run/v1/authorizations/71",
		},
		{
			name: "run authorization charges",
			got:  RunAuthorizationCharges("71"),
			want: "/origins/run/v1/authorizations/71/charges",
		},
		{
			name: "run charges",
			got:  RunCharges("73"),
			want: "/origins/run/v1/runs/73/charges",
		},
		{
			name: "run charge",
			got:  RunCharge("73", "5"),
			want: "/origins/run/v1/runs/73/charges/5",
		},
	}

	for _, testCase := range testCases {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			if testCase.got != testCase.want {
				t.Fatalf("动态查询路径不匹配：got %q, want %q", testCase.got, testCase.want)
			}
		})
	}
}
