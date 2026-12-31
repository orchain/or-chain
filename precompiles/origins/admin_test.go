package origins

import (
	"os"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
	"github.com/holiman/uint256"
	"github.com/stretchr/testify/require"
)

// 将钱包 ABI 快照与链端内嵌接口对比，避免字段顺序或名称变化破坏已发布的调用约定。
func TestAdminABIMatchesBrowser(t *testing.T) {
	raw, err := os.ReadFile("testdata/admin.abi.json")
	require.NoError(t, err)
	require.JSONEq(t, AdminABIJSON, string(raw))
	require.Len(t, AdminABI.Methods, 12)
}

// 只读调用不允许借助管理方法写入，旧快照也不能覆盖已经更新的配置。
func TestAdminStaticAndStale(t *testing.T) {
	p := newPrecompile("admin", AdminAddress, AdminABI, nil, KeeperSet{})
	c := vm.NewContract(common.HexToAddress("0x12"), AdminAddress, uint256.NewInt(0), 100000, nil)
	data, err := AdminABI.Pack("setRewardPaused", [32]byte{}, true)
	require.NoError(t, err)
	c.Input = data
	_, _, err = p.setupABI(c, true)
	require.ErrorIs(t, err, vm.ErrWriteProtection)
	require.ErrorContains(t, checkAdminSnapshot([32]byte{}, []byte("updated")), "STALE")
}
