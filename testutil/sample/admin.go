package sample

import (
	"bytes"
	"context"

	"cosmossdk.io/core/address"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
)

// AdminKeeper 为仅挂载单模块存储的测试提供固定身份源；生产装配使用真实 Tokenomics Keeper。
// 它仍比较解码后的账户字节，避免测试把任意签名者都当作合法管理员。
type AdminKeeper struct {
	Codec   address.Codec
	Address []byte
}

// RequireAdmin 与生产身份检查保持相同的地址语义，允许 Bech32 大小写等价表示。
func (k AdminKeeper) RequireAdmin(_ context.Context, signer string) error {
	decoded, err := k.Codec.StringToBytes(signer)
	if err != nil {
		return err
	}
	if !bytes.Equal(decoded, k.Address) {
		return sdkerrors.ErrUnauthorized.Wrap("signer is not the current admin")
	}
	return nil
}
