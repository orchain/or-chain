package keeper_test

import (
	"fmt"
	"strings"
	"testing"

	"cosmossdk.io/collections"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	"github.com/stretchr/testify/require"

	"orchain/x/resource/keeper"
	"orchain/x/resource/types"
)

func TestResourceAndLeaseQueries(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	owner := testAddress(t, 1)
	lessee := testAddress(t, 2)

	require.NoError(t, f.keeper.SetResourceListing(f.ctx, types.ResourceListing{
		ResourceId:      1,
		Owner:           owner,
		PayoutAddress:   owner,
		Name:            "A100 Node",
		Region:          "us-east",
		SpecSummary:     "A100 80G x 1",
		MonthlyPriceUor: testUOR("2000000000000000000"),
		YearlyPriceUor:  testUOR("2000000000000000000"),
		Status:          types.ResourceStatusAvailable,
		CapacitySlots:   2,
		CreatedAt:       100,
		UpdatedAt:       100,
	}))
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, types.ResourceListing{
		ResourceId:      2,
		Owner:           owner,
		PayoutAddress:   owner,
		Name:            "H100 Node",
		Region:          "us-west",
		SpecSummary:     "H100 80G x 1",
		MonthlyPriceUor: testUOR("3000000000000000000"),
		YearlyPriceUor:  testUOR("3000000000000000000"),
		Status:          types.ResourceStatusDisabled,
		CapacitySlots:   1,
		CreatedAt:       200,
		UpdatedAt:       200,
	}))
	require.NoError(t, f.keeper.SetLeaseRecord(
		f.ctx,
		validV4LeaseRecord(1, 1, lessee, owner, "", types.LeaseStatusCreated),
	))

	resource, err := qs.Resource(f.ctx, &types.QueryResourceRequest{ResourceId: 1})
	require.NoError(t, err)
	require.Equal(t, "A100 Node", resource.Resource.Name)

	resources, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{
		Pagination: &query.PageRequest{Limit: 1, CountTotal: true},
	})
	require.NoError(t, err)
	require.Len(t, resources.Resources, 1)
	require.Equal(t, uint64(1), resources.Resources[0].ResourceId)
	require.Equal(t, uint64(2), resources.Pagination.Total)

	lease, err := qs.Lease(f.ctx, &types.QueryLeaseRequest{LeaseId: 1})
	require.NoError(t, err)
	require.Equal(t, lessee, lease.Lease.Lessee)

	leases, err := qs.Leases(f.ctx, &types.QueryLeasesRequest{
		Pagination: &query.PageRequest{Limit: 10, CountTotal: true},
	})
	require.NoError(t, err)
	require.Len(t, leases.Leases, 1)
	require.Equal(t, uint64(1), leases.Pagination.Total)
}

func TestResourcesApplyFiltersBeforePagination(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	owner := testAddress(t, 1)
	otherOwner := testAddress(t, 2)

	resources := []types.ResourceListing{
		{ResourceId: 1, Owner: owner, PayoutAddress: owner, Name: "disabled-west", Region: "us-west", SpecSummary: "GPU", MonthlyPriceUor: testUOR("1"), YearlyPriceUor: testUOR("1"), Status: types.ResourceStatusDisabled, CapacitySlots: 1},
		{ResourceId: 2, Owner: owner, PayoutAddress: owner, Name: "available-east-first", Region: "us-east", SpecSummary: "GPU", MonthlyPriceUor: testUOR("1"), YearlyPriceUor: testUOR("1"), Status: types.ResourceStatusAvailable, CapacitySlots: 1},
		{ResourceId: 3, Owner: otherOwner, PayoutAddress: otherOwner, Name: "available-east-other-owner", Region: "us-east", SpecSummary: "GPU", MonthlyPriceUor: testUOR("1"), YearlyPriceUor: testUOR("1"), Status: types.ResourceStatusAvailable, CapacitySlots: 1},
		{ResourceId: 4, Owner: owner, PayoutAddress: owner, Name: "available-east-second", Region: "us-east", SpecSummary: "GPU", MonthlyPriceUor: testUOR("1"), YearlyPriceUor: testUOR("1"), Status: types.ResourceStatusAvailable, CapacitySlots: 1},
		{ResourceId: 5, Owner: owner, PayoutAddress: owner, Name: "available-west", Region: "us-west", SpecSummary: "GPU", MonthlyPriceUor: testUOR("1"), YearlyPriceUor: testUOR("1"), Status: types.ResourceStatusAvailable, CapacitySlots: 1},
	}
	for _, resource := range resources {
		require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
	}

	response, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{
		Pagination: &query.PageRequest{Offset: 1, Limit: 1, CountTotal: true},
		Status:     types.ResourceStatusAvailable,
		Region:     "us-east",
		Owner:      owner,
	})

	require.NoError(t, err)
	// 筛选集合只有资源 2 和 4；offset=1 必须跳过第一个匹配项，而不是跳过原始表中的资源 1。
	require.Equal(t, []uint64{4}, []uint64{response.Resources[0].ResourceId})
	// total 必须描述完整筛选集合，不能退化成当前页长度或未筛选资源总数。
	require.Equal(t, uint64(2), response.Pagination.Total)
}

func TestLeasesApplyFiltersBeforePagination(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	owner := testAddress(t, 1)
	otherOwner := testAddress(t, 2)
	lessee := testAddress(t, 3)
	otherLessee := testAddress(t, 4)
	operator := testAddress(t, 5)

	for _, resource := range []types.ResourceListing{
		{ResourceId: 1, Owner: owner, PayoutAddress: owner, Name: "owner-resource", Region: "us-east", SpecSummary: "GPU", MonthlyPriceUor: testUOR("1"), YearlyPriceUor: testUOR("1"), Status: types.ResourceStatusAvailable, CapacitySlots: 10},
		{ResourceId: 2, Owner: otherOwner, PayoutAddress: otherOwner, Name: "other-owner-resource", Region: "us-east", SpecSummary: "GPU", MonthlyPriceUor: testUOR("1"), YearlyPriceUor: testUOR("1"), Status: types.ResourceStatusAvailable, CapacitySlots: 10},
	} {
		require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
	}
	for _, lease := range []types.LeaseRecord{
		validV4LeaseRecord(1, 1, lessee, owner, operator, types.LeaseStatusExpired),
		validV4LeaseRecord(2, 1, lessee, owner, operator, types.LeaseStatusActive),
		validV4LeaseRecord(3, 2, lessee, otherOwner, operator, types.LeaseStatusActive),
		validV4LeaseRecord(4, 1, lessee, owner, operator, types.LeaseStatusActive),
		validV4LeaseRecord(5, 1, otherLessee, owner, operator, types.LeaseStatusActive),
	} {
		require.NoError(t, f.keeper.SetLeaseRecord(f.ctx, lease))
	}

	response, err := qs.Leases(f.ctx, &types.QueryLeasesRequest{
		Pagination: &query.PageRequest{Offset: 1, Limit: 1, CountTotal: true},
		Status:     types.LeaseStatusActive,
		ResourceId: 1,
		Owner:      owner,
		Lessee:     lessee,
	})

	require.NoError(t, err)
	// 四个谓词共同匹配租约 2 和 4；分页必须在解析关联资源 owner 后作用于该集合。
	require.Equal(t, []uint64{4}, []uint64{response.Leases[0].LeaseId})
	require.Equal(t, uint64(2), response.Pagination.Total)
}

func TestResourcesFilteredKeyPaginationPreservesCursorOrder(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(fmt.Sprintf("reverse_%t", reverse), func(t *testing.T) {
			f := initFixture(t)
			qs := keeper.NewQueryServerImpl(f.keeper)
			owner := testAddress(t, 1)
			for _, resource := range []types.ResourceListing{
				{ResourceId: 1, Owner: owner, PayoutAddress: owner, Name: "disabled-first", Region: "us-east", SpecSummary: "GPU", MonthlyPriceUor: testUOR("1"), YearlyPriceUor: testUOR("1"), Status: types.ResourceStatusDisabled, CapacitySlots: 1},
				{ResourceId: 2, Owner: owner, PayoutAddress: owner, Name: "available-first", Region: "us-east", SpecSummary: "GPU", MonthlyPriceUor: testUOR("1"), YearlyPriceUor: testUOR("1"), Status: types.ResourceStatusAvailable, CapacitySlots: 1},
				{ResourceId: 3, Owner: owner, PayoutAddress: owner, Name: "disabled-middle", Region: "us-east", SpecSummary: "GPU", MonthlyPriceUor: testUOR("1"), YearlyPriceUor: testUOR("1"), Status: types.ResourceStatusDisabled, CapacitySlots: 1},
				{ResourceId: 4, Owner: owner, PayoutAddress: owner, Name: "available-second", Region: "us-east", SpecSummary: "GPU", MonthlyPriceUor: testUOR("1"), YearlyPriceUor: testUOR("1"), Status: types.ResourceStatusAvailable, CapacitySlots: 1},
			} {
				require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
			}

			first, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{
				Pagination: &query.PageRequest{Limit: 1, Reverse: reverse},
				Status:     types.ResourceStatusAvailable,
			})
			require.NoError(t, err)
			require.Len(t, first.Resources, 1)
			require.NotEmpty(t, first.Pagination.NextKey)
			wantFirst, wantSecond := uint64(2), uint64(4)
			if reverse {
				wantFirst, wantSecond = wantSecond, wantFirst
			}
			require.Equal(t, wantFirst, first.Resources[0].ResourceId)

			second, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{
				Pagination: &query.PageRequest{Key: first.Pagination.NextKey, Limit: 1, Reverse: reverse},
				Status:     types.ResourceStatusAvailable,
			})
			require.NoError(t, err)
			require.Len(t, second.Resources, 1)
			// next_key 指向第一条未返回的匹配项；正向和反向第二页都不能重复第一页或落到中间未匹配记录。
			require.Equal(t, wantSecond, second.Resources[0].ResourceId)
			require.Empty(t, second.Pagination.NextKey)
		})
	}
}

func TestResourceListQueriesRejectInvalidFiltersAndPagination(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	overlongRegion := strings.Repeat("r", int(types.DefaultMaxRegionLength)+1)
	requests := []struct {
		name string
		run  func() error
	}{
		{name: "resource status", run: func() error {
			_, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{Status: "unknown"})
			return err
		}},
		{name: "resource region whitespace", run: func() error {
			_, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{Region: " us-east"})
			return err
		}},
		{name: "resource region UTF-8", run: func() error {
			_, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{Region: string([]byte{0xff})})
			return err
		}},
		{name: "resource region length", run: func() error {
			_, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{Region: overlongRegion})
			return err
		}},
		{name: "resource owner", run: func() error {
			_, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{Owner: "invalid-owner"})
			return err
		}},
		{name: "lease status", run: func() error { _, err := qs.Leases(f.ctx, &types.QueryLeasesRequest{Status: "unknown"}); return err }},
		{name: "lease owner", run: func() error {
			_, err := qs.Leases(f.ctx, &types.QueryLeasesRequest{Owner: "invalid-owner"})
			return err
		}},
		{name: "lease lessee whitespace", run: func() error {
			_, err := qs.Leases(f.ctx, &types.QueryLeasesRequest{Lessee: " " + testAddress(t, 2)})
			return err
		}},
		{name: "offset and key", run: func() error {
			_, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{Pagination: &query.PageRequest{Offset: 1, Key: []byte{1}, Limit: 1}})
			return err
		}},
	}

	for _, tc := range requests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			// 非法筛选必须在集合遍历前稳定返回 Resource ErrInvalidRequest，不能退化为空列表掩盖客户端错误。
			require.Error(t, err)
			require.True(t, types.ErrInvalidRequest.Is(err), "invalid list query should use invalid request: %v", err)
		})
	}
}

func TestResourceAndLeaseQueriesRejectZeroIDs(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)

	_, err := qs.Resource(f.ctx, &types.QueryResourceRequest{ResourceId: 0})
	// resource_id=0 是非法主键，查询层不能把它伪装成普通 not found。
	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err), "expected invalid resource request, got %v", err)

	_, err = qs.Lease(f.ctx, &types.QueryLeaseRequest{LeaseId: 0})
	// lease_id=0 同样应提前作为参数错误返回，便于 gRPC/REST 调用方定位输入问题。
	require.Error(t, err)
	require.True(t, types.ErrInvalidRequest.Is(err), "expected invalid lease request, got %v", err)
}

func TestResourceAndLeaseQueriesReturnDecodeErrorsForCorruptedState(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)

	resourceKey, err := collections.EncodeKeyWithPrefix(types.ResourceListingsKey, f.keeper.ResourceListings.KeyCodec(), uint64(1))
	require.NoError(t, err)
	// 资源主表坏字节表示链上状态损坏，应让调用方看到底层错误，而不是误判为资源不存在。
	sdk.UnwrapSDKContext(f.ctx).KVStore(f.storeKey).Set(resourceKey, []byte("not-a-valid-resource"))
	_, err = qs.Resource(f.ctx, &types.QueryResourceRequest{ResourceId: 1})
	require.Error(t, err)
	require.False(t, types.ErrResourceNotFound.Is(err), "decode errors must not be reported as resource not found")

	leaseKey, err := collections.EncodeKeyWithPrefix(types.LeaseRecordsKey, f.keeper.LeaseRecords.KeyCodec(), uint64(1))
	require.NoError(t, err)
	// 租赁记录坏字节也必须暴露为解码/状态错误，避免运维误以为只是 lease_id 查错。
	sdk.UnwrapSDKContext(f.ctx).KVStore(f.storeKey).Set(leaseKey, []byte("not-a-valid-lease"))
	_, err = qs.Lease(f.ctx, &types.QueryLeaseRequest{LeaseId: 1})
	require.Error(t, err)
	require.False(t, types.ErrLeaseNotFound.Is(err), "decode errors must not be reported as lease not found")
}

func TestResourcesRejectMismatchedStoredResourceIDAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	owner := testAddress(t, 1)
	require.NoError(t, f.keeper.ResourceListings.Set(f.ctx, 1, types.ResourceListing{
		ResourceId:      2,
		Owner:           owner,
		Name:            "Corrupted Resource",
		Region:          "us-east",
		MonthlyPriceUor: testUOR("2000000000000000000"),
		YearlyPriceUor:  testUOR("2000000000000000000"),
		Status:          types.ResourceStatusAvailable,
		CapacitySlots:   1,
	}))

	_, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{})

	require.ErrorContains(t, err, "resource_id")
	// 资源市场列表不能输出 key/value 主键不一致的资源，否则后续租赁会引用不可预测的资源 ID。
	require.True(t, types.ErrInternal.Is(err), "mismatched stored resource id in list should use Resource internal error: %v", err)
}

func TestResourceQueriesRejectInvalidStoredResourceFieldsAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, types.ResourceListing{
		ResourceId:      1,
		Owner:           "invalid-owner",
		Name:            "Corrupted Owner Resource",
		Region:          "us-east",
		MonthlyPriceUor: testUOR("2000000000000000000"),
		YearlyPriceUor:  testUOR("2000000000000000000"),
		Status:          types.ResourceStatusAvailable,
		CapacitySlots:   1,
	}))

	_, err := qs.Resource(f.ctx, &types.QueryResourceRequest{ResourceId: 1})
	require.ErrorContains(t, err, "resource owner")
	// Resource 详情是 Worker/Cloud 页面读取入口，坏 owner 不能作为正常资源返回给前端。
	require.True(t, types.ErrInternal.Is(err), "invalid stored resource fields should use Resource internal error: %v", err)

	_, err = qs.Resources(f.ctx, &types.QueryResourcesRequest{})
	require.ErrorContains(t, err, "resource owner")
	require.True(t, types.ErrInternal.Is(err), "invalid stored resource fields in list should use Resource internal error: %v", err)
}

func TestResourceQueriesRejectMissingStoredSpecSummaryAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	owner := testAddress(t, 1)
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, types.ResourceListing{
		ResourceId:    1,
		Owner:         owner,
		PayoutAddress: owner,
		Name:          "Unspecified Resource",
		Region:        "us-east",
		// spec_summary 是 Worker/Cloud 页面展示资源能力的核心字段，查询层不能输出空规格摘要。
		SpecSummary:     " ",
		MonthlyPriceUor: testUOR("2000000000000000000"),
		YearlyPriceUor:  testUOR("2000000000000000000"),
		Status:          types.ResourceStatusAvailable,
		CapacitySlots:   1,
	}))

	_, err := qs.Resource(f.ctx, &types.QueryResourceRequest{ResourceId: 1})
	require.ErrorContains(t, err, "spec_summary")
	require.True(t, types.ErrInternal.Is(err), "missing stored spec_summary should use Resource internal error: %v", err)

	_, err = qs.Resources(f.ctx, &types.QueryResourcesRequest{})
	require.ErrorContains(t, err, "spec_summary")
	require.True(t, types.ErrInternal.Is(err), "missing stored spec_summary in list should use Resource internal error: %v", err)
}

func TestResourceQueriesRejectInvalidStoredUTF8AsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, types.ResourceListing{
		ResourceId:      1,
		Owner:           testAddress(t, 1),
		PayoutAddress:   testAddress(t, 1),
		Name:            "A100 Node",
		Region:          string([]byte{0xff}),
		SpecSummary:     "A100 80G x 1",
		MonthlyPriceUor: testUOR("1"),
		YearlyPriceUor:  testUOR("1"),
		Status:          types.ResourceStatusAvailable,
		CapacitySlots:   1,
	}))

	_, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{})

	// 旧迁移或直接 KV 写入可能绕过 Msg；读侧必须阻止非法 UTF-8 进入 REST JSON，而不是输出替换字符伪造原值。
	require.ErrorContains(t, err, "UTF-8")
	require.True(t, types.ErrInternal.Is(err), "invalid stored UTF-8 should use Resource internal error: %v", err)
}

func TestResourceQueriesCanonicalizeLegacyStoredText(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	resource := validResourceListing(t, 1, 1, 1, types.ResourceStatusAvailable)
	resource.Name = "  Legacy A100  "
	resource.Region = "  us-east  "
	resource.SpecSummary = "  A100 80G x 1  "
	require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))

	detail, err := qs.Resource(f.ctx, &types.QueryResourceRequest{ResourceId: 1})
	require.NoError(t, err)
	list, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{Region: "us-east"})
	require.NoError(t, err)
	require.Len(t, list.Resources, 1)

	// 历史 Genesis 可能留下首尾空白；查询应按当前 Msg 写路径的规范文本筛选和输出，
	// 避免同一条资源只能用 API 明确禁止的带空白 region 才能命中。
	for _, got := range []types.ResourceListing{detail.Resource, list.Resources[0]} {
		require.Equal(t, "Legacy A100", got.Name)
		require.Equal(t, "us-east", got.Region)
		require.Equal(t, "A100 80G x 1", got.SpecSummary)
	}
}

func TestResourceQueriesRejectInvalidStoredTimestampsAsInternal(t *testing.T) {
	tests := []struct {
		name      string
		queryKind string
		mutate    func(*types.ResourceListing, *types.LeaseRecord)
	}{
		{
			name:      "resource created_at is negative",
			queryKind: "resource",
			mutate: func(resource *types.ResourceListing, _ *types.LeaseRecord) {
				resource.CreatedAt = -1
			},
		},
		{
			name:      "resource updated_at precedes created_at",
			queryKind: "resource",
			mutate: func(resource *types.ResourceListing, _ *types.LeaseRecord) {
				resource.CreatedAt = 10
				resource.UpdatedAt = 9
			},
		},
		{
			name:      "lease created_at is negative",
			queryKind: "lease",
			mutate: func(_ *types.ResourceListing, lease *types.LeaseRecord) {
				lease.CreatedAt = -1
			},
		},
		{
			name:      "lease updated_at precedes created_at",
			queryKind: "lease",
			mutate: func(_ *types.ResourceListing, lease *types.LeaseRecord) {
				lease.CreatedAt = 10
				lease.UpdatedAt = 9
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := initFixture(t)
			qs := keeper.NewQueryServerImpl(f.keeper)
			resource := validResourceListing(t, 1, 1, 2, types.ResourceStatusAvailable)
			lease := types.LeaseRecord{
				LeaseId:    1,
				ResourceId: 1,
				Lessee:     testAddress(t, 2),
				Status:     types.LeaseStatusCreated,
				StartAt:    100,
				EndAt:      100 + int64(types.MonthTermSeconds),
				CreatedAt:  10,
				UpdatedAt:  20,
			}
			tc.mutate(&resource, &lease)
			require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
			require.NoError(t, f.keeper.SetLeaseRecord(f.ctx, lease))

			var err error
			if tc.queryKind == "resource" {
				_, err = qs.Resource(f.ctx, &types.QueryResourceRequest{ResourceId: resource.ResourceId})
			} else {
				_, err = qs.Lease(f.ctx, &types.QueryLeaseRequest{LeaseId: lease.LeaseId})
			}

			// 这些时间来自已落库记录而不是查询参数；负数或倒序必须按内部状态损坏拒绝，
			// 不能让 REST/索引器把错误时间轴当成合法资源生命周期继续同步。
			require.ErrorContains(t, err, "timestamps")
			require.True(t, types.ErrInternal.Is(err), "invalid stored timestamps should use Resource internal error: %v", err)
		})
	}
}

func TestResourceQueryFiltersRejectNonEVMAddressLengths(t *testing.T) {
	for _, length := range []int{19, 21} {
		t.Run(fmt.Sprintf("%d_bytes", length), func(t *testing.T) {
			f := initFixture(t)
			qs := keeper.NewQueryServerImpl(f.keeper)
			nonEVMAddress := testAddressWithLength(t, 8, length)

			_, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{Owner: nonEVMAddress})
			// owner 筛选最终与预编译固定 20 字节地址对应；仅 Bech32 可解码不足以构成合法查询条件。
			require.ErrorContains(t, err, "20 bytes")
			require.True(t, types.ErrInvalidRequest.Is(err), "non-EVM owner filter should be invalid request: %v", err)

			_, err = qs.Leases(f.ctx, &types.QueryLeasesRequest{Lessee: nonEVMAddress})
			// lease.lessee 筛选和链上记录使用相同地址域，必须在遍历状态前拒绝不兼容 EVM 的长度。
			require.ErrorContains(t, err, "20 bytes")
			require.True(t, types.ErrInvalidRequest.Is(err), "non-EVM lessee filter should be invalid request: %v", err)
		})
	}
}

func TestResourceQueryFiltersRejectZeroAddress(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	zeroAddress := testAddressWithLength(t, 0, 20)

	_, err := qs.Resources(f.ctx, &types.QueryResourcesRequest{Owner: zeroAddress})
	// 零地址不是可保存的资源 owner，查询层应把它当成非法条件，而不是返回含义模糊的空页。
	require.ErrorContains(t, err, "zero address")
	require.True(t, types.ErrInvalidRequest.Is(err), "zero owner filter should be invalid request: %v", err)

	_, err = qs.Leases(f.ctx, &types.QueryLeasesRequest{Lessee: zeroAddress})
	// lessee 筛选复用同一 actor 不变量，确保 REST、gRPC 与 Msg 对零地址的解释完全一致。
	require.ErrorContains(t, err, "zero address")
	require.True(t, types.ErrInvalidRequest.Is(err), "zero lessee filter should be invalid request: %v", err)
}

func TestResourceQueriesRejectNonEVMStoredAddressLengthsAsInternal(t *testing.T) {
	for _, length := range []int{19, 21} {
		for _, field := range []string{"resource owner", "lease lessee", "lease operator"} {
			t.Run(fmt.Sprintf("%s/%d_bytes", field, length), func(t *testing.T) {
				f := initFixture(t)
				qs := keeper.NewQueryServerImpl(f.keeper)
				resource := validResourceListing(t, 1, 1, 2, types.ResourceStatusAvailable)
				lease := types.LeaseRecord{
					LeaseId:    1,
					ResourceId: 1,
					Lessee:     testAddress(t, 2),
					Status:     types.LeaseStatusCreated,
					StartAt:    100,
					EndAt:      100 + int64(types.MonthTermSeconds),
				}
				nonEVMAddress := testAddressWithLength(t, 9, length)
				switch field {
				case "resource owner":
					resource.Owner = nonEVMAddress
				case "lease lessee":
					lease.Lessee = nonEVMAddress
				case "lease operator":
					lease.Status = types.LeaseStatusActive
					lease.Operator = nonEVMAddress
				}
				require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
				require.NoError(t, f.keeper.SetLeaseRecord(f.ctx, lease))

				var err error
				if field == "resource owner" {
					_, err = qs.Resource(f.ctx, &types.QueryResourceRequest{ResourceId: resource.ResourceId})
				} else {
					_, err = qs.Lease(f.ctx, &types.QueryLeaseRequest{LeaseId: lease.LeaseId})
				}

				// 这些地址已经来自共识状态；发现非 20 字节时应报告内部状态损坏，而不是把坏记录返回给 REST/EVM。
				require.ErrorContains(t, err, "20 bytes")
				require.True(t, types.ErrInternal.Is(err), "non-EVM stored %s should be internal: %v", field, err)
			})
		}
	}
}

func TestResourceQueriesRejectStoredZeroAddressesAsInternal(t *testing.T) {
	zeroAddress := testAddressWithLength(t, 0, 20)
	for _, field := range []string{"resource owner", "lease lessee", "lease operator"} {
		t.Run(field, func(t *testing.T) {
			f := initFixture(t)
			qs := keeper.NewQueryServerImpl(f.keeper)
			resource := validResourceListing(t, 1, 1, 2, types.ResourceStatusAvailable)
			lease := types.LeaseRecord{
				LeaseId:    1,
				ResourceId: 1,
				Lessee:     testAddress(t, 2),
				Status:     types.LeaseStatusCreated,
				StartAt:    100,
				EndAt:      100 + int64(types.MonthTermSeconds),
			}
			switch field {
			case "resource owner":
				resource.Owner = zeroAddress
			case "lease lessee":
				lease.Lessee = zeroAddress
			case "lease operator":
				lease.Status = types.LeaseStatusActive
				lease.Operator = zeroAddress
			}
			require.NoError(t, f.keeper.SetResourceListing(f.ctx, resource))
			require.NoError(t, f.keeper.SetLeaseRecord(f.ctx, lease))

			var err error
			if field == "resource owner" {
				_, err = qs.Resource(f.ctx, &types.QueryResourceRequest{ResourceId: resource.ResourceId})
			} else {
				_, err = qs.Lease(f.ctx, &types.QueryLeaseRequest{LeaseId: lease.LeaseId})
			}

			// 这里模拟旧版本或手工迁移已经写入零地址；读侧必须按共识状态损坏阻断传播，
			// 不能把不可签名身份继续导出给 REST、索引器或 EVM 合约。
			require.ErrorContains(t, err, "zero address")
			require.True(t, types.ErrInternal.Is(err), "stored zero %s should be internal: %v", field, err)
		})
	}
}

func TestResourceQueriesRejectCapacityStatusMismatchAsInternal(t *testing.T) {
	cases := []struct {
		name           string
		resourceStatus string
		capacitySlots  uint32
		leases         []types.LeaseRecord
		want           string
	}{
		{
			name:           "full available resource",
			resourceStatus: types.ResourceStatusAvailable,
			capacitySlots:  1,
			leases: []types.LeaseRecord{
				{LeaseId: 1, ResourceId: 1, Lessee: testAddress(t, 2), Status: types.LeaseStatusCreated, StartAt: 100, EndAt: 100 + int64(types.MonthTermSeconds)},
			},
			want: "full but status is available",
		},
		{
			name:           "non full leased resource",
			resourceStatus: types.ResourceStatusLeased,
			capacitySlots:  2,
			leases: []types.LeaseRecord{
				{LeaseId: 1, ResourceId: 1, Lessee: testAddress(t, 2), Status: types.LeaseStatusCreated, StartAt: 100, EndAt: 100 + int64(types.MonthTermSeconds)},
			},
			want: "not full but status is leased",
		},
		{
			name:           "over capacity resource",
			resourceStatus: types.ResourceStatusLeased,
			capacitySlots:  1,
			leases: []types.LeaseRecord{
				{LeaseId: 1, ResourceId: 1, Lessee: testAddress(t, 2), Status: types.LeaseStatusCreated, StartAt: 100, EndAt: 100 + int64(types.MonthTermSeconds)},
				{LeaseId: 2, ResourceId: 1, Lessee: testAddress(t, 3), Status: types.LeaseStatusCreated, StartAt: 120, EndAt: 120 + int64(types.MonthTermSeconds)},
			},
			want: "occupied leases exceed capacity_slots",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := initFixture(t)
			qs := keeper.NewQueryServerImpl(f.keeper)
			require.NoError(t, f.keeper.SetResourceListing(f.ctx, types.ResourceListing{
				ResourceId:      1,
				Owner:           testAddress(t, 1),
				PayoutAddress:   testAddress(t, 1),
				Name:            "A100 Node",
				Region:          "us-east",
				SpecSummary:     "A100 80G x 1",
				MonthlyPriceUor: testUOR("2000000000000000000"),
				YearlyPriceUor:  testUOR("2000000000000000000"),
				Status:          tc.resourceStatus,
				CapacitySlots:   tc.capacitySlots,
			}))
			for _, lease := range tc.leases {
				require.NoError(t, f.keeper.SetLeaseRecord(f.ctx, lease))
			}

			_, err := qs.Resource(f.ctx, &types.QueryResourceRequest{ResourceId: 1})
			require.ErrorContains(t, err, tc.want)
			// Resource.status 是容量占用派生状态；查询层不能展示 genesis/运行时都无法产生的库存组合。
			require.True(t, types.ErrInternal.Is(err), "capacity/status mismatch should use Resource internal error: %v", err)

			_, err = qs.Resources(f.ctx, &types.QueryResourcesRequest{})
			require.ErrorContains(t, err, tc.want)
			require.True(t, types.ErrInternal.Is(err), "capacity/status mismatch in list should use Resource internal error: %v", err)
		})
	}
}

func TestLeasesRejectMismatchedStoredLeaseIDAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	lessee := testAddress(t, 1)
	require.NoError(t, f.keeper.LeaseRecords.Set(f.ctx, 1, types.LeaseRecord{
		LeaseId:    2,
		ResourceId: 1,
		Lessee:     lessee,
		Status:     types.LeaseStatusCreated,
		StartAt:    100,
		EndAt:      3700,
		CreatedAt:  100,
		UpdatedAt:  100,
	}))

	_, err := qs.Leases(f.ctx, &types.QueryLeasesRequest{})

	require.ErrorContains(t, err, "lease_id")
	// 租赁列表同样是 Worker/用户侧同步来源，必须拒绝主键漂移的 LeaseRecord。
	require.True(t, types.ErrInternal.Is(err), "mismatched stored lease id in list should use Resource internal error: %v", err)
}

func TestLeaseQueriesRejectInvalidStoredLeaseFieldsAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	// 先提供合法关联资源，使断言只覆盖损坏的 lessee，而不是被孤儿外键检查提前拦截。
	require.NoError(t, f.keeper.SetResourceListing(
		f.ctx,
		validResourceListing(t, 1, 1, 1, types.ResourceStatusLeased),
	))
	require.NoError(t, f.keeper.SetLeaseRecord(f.ctx, types.LeaseRecord{
		LeaseId:    1,
		ResourceId: 1,
		Lessee:     "invalid-lessee",
		Status:     types.LeaseStatusCreated,
		StartAt:    100,
		EndAt:      100 + int64(types.MonthTermSeconds),
	}))

	_, err := qs.Lease(f.ctx, &types.QueryLeaseRequest{LeaseId: 1})
	require.ErrorContains(t, err, "lessee")
	// Lease 详情会被用户和 Worker 同步使用，坏 lessee 不能被当作正常租赁关系返回。
	require.True(t, types.ErrInternal.Is(err), "invalid stored lease fields should use Resource internal error: %v", err)

	_, err = qs.Leases(f.ctx, &types.QueryLeasesRequest{})
	require.ErrorContains(t, err, "lessee")
	require.True(t, types.ErrInternal.Is(err), "invalid stored lease fields in list should use Resource internal error: %v", err)
}

func TestLeaseQueriesRejectMissingReferencedResourceAsInternal(t *testing.T) {
	f := initFixture(t)
	qs := keeper.NewQueryServerImpl(f.keeper)
	require.NoError(t, f.keeper.SetLeaseRecord(f.ctx, types.LeaseRecord{
		LeaseId:    1,
		ResourceId: 99,
		Lessee:     testAddress(t, 1),
		Status:     types.LeaseStatusCreated,
		StartAt:    100,
		EndAt:      100 + int64(types.MonthTermSeconds),
	}))

	_, err := qs.Lease(f.ctx, &types.QueryLeaseRequest{LeaseId: 1})
	require.ErrorContains(t, err, "missing resource")
	// LeaseRecord.resource_id 是资源容量和租赁展示的外键；
	// 查询层不能返回无法关联 ResourceListing 的孤儿租约。
	require.True(t, types.ErrInternal.Is(err), "missing referenced resource should use Resource internal error: %v", err)

	_, err = qs.Leases(f.ctx, &types.QueryLeasesRequest{})
	require.ErrorContains(t, err, "missing resource")
	require.True(t, types.ErrInternal.Is(err), "missing referenced resource in list should use Resource internal error: %v", err)
}
