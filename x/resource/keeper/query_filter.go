package keeper

import (
	"bytes"
	"context"
	"strings"
	"unicode/utf8"

	"github.com/ethereum/go-ethereum/common"

	"orchain/x/resource/types"
)

// resourceListFilter 保存已经完成语法校验和地址解码的资源列表条件。
// owner 使用 bytes 而非 Bech32 文本比较，兼容同一 20 字节账户的合法大小写表示。
type resourceListFilter struct {
	status     string
	region     string
	ownerBytes []byte
}

// newResourceListFilter 在遍历链状态前一次性校验外部筛选参数，避免无效条件触发全表扫描。
func (k Keeper) newResourceListFilter(params types.Params, req *types.QueryResourcesRequest) (resourceListFilter, error) {
	if req.Status != "" && !types.IsValidResourceStatus(req.Status) {
		return resourceListFilter{}, types.ErrInvalidRequest.Wrap("resource status filter is invalid")
	}
	if err := validateExactQueryText("region", req.Region, params.MaxRegionLength); err != nil {
		return resourceListFilter{}, err
	}
	ownerBytes, err := k.decodeOptionalQueryAddress("owner", req.Owner)
	if err != nil {
		return resourceListFilter{}, err
	}
	return resourceListFilter{status: req.Status, region: req.Region, ownerBytes: ownerBytes}, nil
}

// predicate 返回确定性的资源谓词；只有全部条件命中后，记录才会进入分页计数。
func (filter resourceListFilter) predicate(k Keeper) func(uint64, types.ResourceListing) (bool, error) {
	return func(id uint64, resource types.ResourceListing) (bool, error) {
		if resource.ResourceId != id {
			// 即使坏记录最终不命中过滤条件，也不能让 key/value 主键漂移被筛选掩盖。
			return false, types.ErrInternal.Wrapf("resource_id mismatch: key %d value %d", id, resource.ResourceId)
		}
		if filter.status != "" && resource.Status != filter.status {
			return false, nil
		}
		if filter.region != "" && strings.TrimSpace(resource.Region) != filter.region {
			// 旧 Genesis 可能在运行时规范化逻辑引入前保存过首尾空白；
			// 按当前 canonical region 比较，才能让合法的公开筛选条件继续命中该资源。
			return false, nil
		}
		if filter.ownerBytes != nil {
			storedOwner, err := decodeStoredResourceOwner(k.addressCodec, resource.Owner)
			if err != nil {
				return false, err
			}
			if !bytes.Equal(storedOwner, filter.ownerBytes) {
				return false, nil
			}
		}
		return true, nil
	}
}

// leaseListFilter 保存租赁本身的条件，以及需要通过 ResourceListing 外键解析的 owner 条件。
type leaseListFilter struct {
	status      string
	resourceID  uint64
	ownerBytes  []byte
	lesseeBytes []byte
}

// newLeaseListFilter 把外部字符串条件转换为可安全重复使用的内部筛选值。
func (k Keeper) newLeaseListFilter(req *types.QueryLeasesRequest) (leaseListFilter, error) {
	if req.Status != "" && !types.IsValidLeaseStatus(req.Status) {
		return leaseListFilter{}, types.ErrInvalidRequest.Wrap("lease status filter is invalid")
	}
	ownerBytes, err := k.decodeOptionalQueryAddress("owner", req.Owner)
	if err != nil {
		return leaseListFilter{}, err
	}
	lesseeBytes, err := k.decodeOptionalQueryAddress("lessee", req.Lessee)
	if err != nil {
		return leaseListFilter{}, err
	}
	return leaseListFilter{
		status:      req.Status,
		resourceID:  req.ResourceId,
		ownerBytes:  ownerBytes,
		lesseeBytes: lesseeBytes,
	}, nil
}

// predicate 返回租赁筛选谓词；owner 条件通过租赁的 resource_id 读取对应资源后判断。
func (filter leaseListFilter) predicate(ctx context.Context, k Keeper) func(uint64, types.LeaseRecord) (bool, error) {
	return func(id uint64, lease types.LeaseRecord) (bool, error) {
		if lease.LeaseId != id {
			// 筛选不能把损坏的租赁主键隐藏起来，否则不同过滤组合会对同一链状态给出互相矛盾的健康结论。
			return false, types.ErrInternal.Wrapf("lease_id mismatch: key %d value %d", id, lease.LeaseId)
		}
		if filter.status != "" && lease.Status != filter.status {
			return false, nil
		}
		if filter.resourceID != 0 && lease.ResourceId != filter.resourceID {
			return false, nil
		}
		if filter.lesseeBytes != nil {
			storedLessee, err := decodeStoredLeaseAddress(k, "lessee", lease.Lessee)
			if err != nil {
				return false, err
			}
			if !bytes.Equal(storedLessee, filter.lesseeBytes) {
				return false, nil
			}
		}
		if filter.ownerBytes != nil {
			resource, err := k.GetResourceListing(ctx, lease.ResourceId)
			if err != nil {
				if types.ErrResourceNotFound.Is(err) {
					// owner 是从关联 ResourceListing 派生的筛选字段；孤儿租约属于链状态损坏，而不是普通“不匹配”。
					return false, types.ErrInternal.Wrapf("lease %d references missing resource %d", lease.LeaseId, lease.ResourceId)
				}
				return false, err
			}
			storedOwner, err := decodeStoredResourceOwner(k.addressCodec, resource.Owner)
			if err != nil {
				return false, err
			}
			if !bytes.Equal(storedOwner, filter.ownerBytes) {
				return false, nil
			}
		}
		return true, nil
	}
}

// decodeOptionalQueryAddress 把可选 Bech32 条件解码为严格 20 字节的 EVM 兼容账户。
func (k Keeper) decodeOptionalQueryAddress(label string, value string) ([]byte, error) {
	if value == "" {
		return nil, nil
	}
	if strings.TrimSpace(value) != value {
		return nil, types.ErrInvalidRequest.Wrapf("%s filter must not contain surrounding whitespace", label)
	}
	decoded, err := k.addressCodec.StringToBytes(value)
	if err != nil {
		return nil, types.ErrInvalidRequest.Wrapf("invalid %s filter: %v", label, err)
	}
	if len(decoded) != common.AddressLength {
		// 筛选地址必须与资源状态和 EVM ABI 使用同一 20 字节地址域，不能让可变长度 Bech32 产生伪匹配。
		return nil, types.ErrInvalidRequest.Wrapf("invalid %s filter: address must decode to %d bytes", label, common.AddressLength)
	}
	if common.BytesToAddress(decoded) == (common.Address{}) {
		// 资源模块不会保存零地址 actor；在遍历状态前拒绝零地址筛选，
		// 避免客户端把“不可能存在的身份”误解为一个合法但恰好无结果的账户。
		return nil, types.ErrInvalidRequest.Wrapf("invalid %s filter: zero address is not allowed", label)
	}
	return decoded, nil
}

// validateExactQueryText 校验需要按原文精确匹配的列表条件，不自动修剪或替换非法 UTF-8。
func validateExactQueryText(label string, value string, max uint64) error {
	if value == "" {
		return nil
	}
	if !utf8.ValidString(value) {
		return types.ErrInvalidRequest.Wrapf("%s filter must be valid UTF-8", label)
	}
	if strings.TrimSpace(value) != value {
		return types.ErrInvalidRequest.Wrapf("%s filter must not contain surrounding whitespace", label)
	}
	if max > 0 && uint64(utf8.RuneCountInString(value)) > max {
		return types.ErrInvalidRequest.Wrapf("%s filter length exceeds %d", label, max)
	}
	return nil
}

// decodeStoredLeaseAddress 复用统一存量地址不变量，并在错误中保留 lease 字段上下文。
func decodeStoredLeaseAddress(k Keeper, label string, value string) ([]byte, error) {
	// 列表谓词读取的是已落库租赁身份；长度不兼容 EVM 时必须暴露内部状态损坏，不能当作普通“不匹配”。
	return decodeStoredAddress(k.addressCodec, "lease "+label, value)
}
