package keeper

import (
	"context"

	"cosmossdk.io/collections"
	"github.com/cosmos/cosmos-sdk/types/query"

	"orchain/x/resource/types"
)

// collectionFilteredPaginate 在遍历集合时先执行谓词，再对命中记录计算 offset、limit 和 total。
// Cosmos SDK v0.53 的 CollectionFilteredPaginate 在 offset 模式下会先跳过原始 KV，
// 因而不适合需要“筛选集合分页”的公开查询；这里仅在 key 模式复用 SDK 已验证的游标实现，
// offset 模式则显式按命中数推进，保证后端索引正常与回退链查询时具有完全相同的分页语义。
func collectionFilteredPaginate[K, V any, C query.Collection[K, V], T any](
	ctx context.Context,
	collection C,
	pageReq *query.PageRequest,
	predicate func(K, V) (bool, error),
	transform func(K, V) (T, error),
) ([]T, *query.PageResponse, error) {
	normalized := normalizeFilteredPageRequest(pageReq)
	if normalized.Offset > 0 && len(normalized.Key) > 0 {
		return nil, nil, types.ErrInvalidRequest.Wrap("pagination offset and key cannot both be set")
	}

	if len(normalized.Key) > 0 {
		// key 本身指向上一页尚未返回的首个命中项；SDK 的 key 分支会逐项执行谓词，
		// 不存在 offset 分支“先跳原始 KV”的缺陷，并且能正确处理 reverse 游标边界。
		return query.CollectionFilteredPaginate(ctx, collection, normalized, predicate, transform)
	}

	order := collections.OrderAscending
	if normalized.Reverse {
		order = collections.OrderDescending
	}
	iterator, err := collection.IterateRaw(ctx, nil, nil, order)
	if err != nil {
		return nil, nil, err
	}
	defer iterator.Close()

	results := make([]T, 0)
	var (
		matched   uint64
		collected uint64
		nextKey   []byte
	)
	for ; iterator.Valid(); iterator.Next() {
		entry, err := iterator.KeyValue()
		if err != nil {
			return nil, nil, err
		}
		include := true
		if predicate != nil {
			include, err = predicate(entry.Key, entry.Value)
			if err != nil {
				return nil, nil, err
			}
		}
		if !include {
			continue
		}

		// matched 只统计通过谓词的记录；因此 offset 跳过的是命中项，而不是底层集合项。
		if matched >= normalized.Offset {
			if collected < normalized.Limit {
				item, err := transform(entry.Key, entry.Value)
				if err != nil {
					return nil, nil, err
				}
				results = append(results, item)
				collected++
			} else if nextKey == nil {
				// next_key 必须指向第一个尚未返回的命中记录；指向任意未筛选 KV 会让下一页重复扫描且可能产生空页。
				nextKey, err = encodeCollectionPageKey(collection, entry.Key)
				if err != nil {
					return nil, nil, err
				}
				if !normalized.CountTotal {
					return results, &query.PageResponse{NextKey: nextKey}, nil
				}
			}
		}
		matched++
	}

	response := &query.PageResponse{NextKey: nextKey}
	if normalized.CountTotal {
		response.Total = matched
	}
	return results, response, nil
}

// normalizeFilteredPageRequest 复制请求并补齐 Cosmos SDK 默认值，保证不会修改调用者持有的 protobuf。
func normalizeFilteredPageRequest(pageReq *query.PageRequest) *query.PageRequest {
	if pageReq == nil {
		pageReq = &query.PageRequest{}
	}
	normalized := *pageReq
	if len(normalized.Key) == 0 {
		normalized.Key = nil
	}
	if normalized.Limit == 0 {
		// 与 Cosmos SDK 标准分页保持一致：未设置 limit 时使用默认值，并返回完整 total。
		normalized.Limit = query.DefaultLimit
		normalized.CountTotal = true
	}
	return &normalized
}

// encodeCollectionPageKey 使用集合自己的 KeyCodec 生成可被下一次 SDK key 分页直接消费的游标。
func encodeCollectionPageKey[K, V any, C query.Collection[K, V]](collection C, key K) ([]byte, error) {
	encoded := make([]byte, collection.KeyCodec().Size(key))
	_, err := collection.KeyCodec().Encode(encoded, key)
	if err != nil {
		return nil, err
	}
	return encoded, nil
}
