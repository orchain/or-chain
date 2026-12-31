package chainprofile

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTargetProfilePreservesFiveSecondWallClockSemantics(t *testing.T) {
	// 这些断言同时约束目标出块时间和所有按“区块数”表达的业务窗口，
	// 防止只把 timeout_commit 改成 500ms 后，实际业务期限被无意缩短十倍。
	require.Equal(t, 500*time.Millisecond, TargetTimeoutCommit)
	// gossip 退避属于节点传输调优，不参与通胀/惩罚等链上墙钟换算，但必须由同一生产 profile 锁定。
	require.Equal(t, 10*time.Millisecond, TargetPeerGossipSleep)
	require.Equal(t, 10*time.Millisecond, TargetP2PFlushThrottle)
	require.Equal(t, 365*24*time.Hour+6*time.Hour, time.Duration(TargetBlocksPerYear)*TargetTimeoutCommit)
	require.Equal(t, 500*time.Second, time.Duration(TargetSignedBlocksWindow)*TargetTimeoutCommit)
	require.Equal(t, 500_000*time.Second, time.Duration(TargetEvidenceMaxAgeNumBlocks)*TargetTimeoutCommit)
	// Run 业务超时直接按秒定义，不再依赖 TargetTimeoutCommit 是否等于实际出块间隔。
	require.Equal(t, 5*time.Hour, time.Duration(TargetRunTimeoutSeconds)*time.Second)
	require.Equal(t, 5_000*time.Second, time.Duration(TargetSnapshotInterval)*TargetTimeoutCommit)
	require.Equal(t, uint32(80), TargetBaseFeeChangeDenominator)
}
