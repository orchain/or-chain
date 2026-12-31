package platform

import (
	"strings"
	"testing"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	"github.com/ethereum/go-ethereum/common"
	"github.com/stretchr/testify/require"
)

// platformTestAddress 从确定的 20 字节构造测试地址，避免测试依赖任何生产默认 Operator。
func platformTestAddress(t *testing.T, seed byte) string {
	t.Helper()
	payload := bytesOf(seed)
	encoded, err := bech32.ConvertAndEncode("origins", payload)
	require.NoError(t, err)
	return encoded
}

func TestNormalizeOriginsAccountAddressAcceptsBech32AndEVMHex(t *testing.T) {
	want := platformTestAddress(t, 0x31)
	hexAddress := common.BytesToAddress(bytesOf(0x31)).Hex()

	for _, input := range []string{want, strings.ToUpper(want), "  " + want + "  ", hexAddress} {
		t.Run(input, func(t *testing.T) {
			got, err := NormalizeOriginsAccountAddress(input)
			require.NoError(t, err)
			require.Equal(t, want, got)
		})
	}
}

func TestNormalizeOriginsAccountAddressRejectsUnsafeInputs(t *testing.T) {
	shortAddress, err := bech32.ConvertAndEncode("origins", make([]byte, common.AddressLength-1))
	require.NoError(t, err)
	wrongHRP, err := bech32.ConvertAndEncode("cosmos", bytesOf(0x41))
	require.NoError(t, err)
	zeroAddress, err := bech32.ConvertAndEncode("origins", make([]byte, common.AddressLength))
	require.NoError(t, err)

	tests := []struct {
		name      string
		input     string
		errorPart string
	}{
		{name: "empty", input: "  ", errorPart: "address"},
		{name: "invalid checksum", input: platformTestAddress(t, 0x42) + "x", errorPart: "bech32"},
		{name: "wrong prefix", input: wrongHRP, errorPart: "prefix"},
		{name: "wrong length", input: shortAddress, errorPart: "20 bytes"},
		{name: "zero bech32", input: zeroAddress, errorPart: "zero"},
		{name: "zero EVM", input: common.Address{}.Hex(), errorPart: "zero"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := NormalizeOriginsAccountAddress(test.input)
			require.ErrorContains(t, err, test.errorPart)
		})
	}
}

func TestConfiguredExecutorAddressUsesOnlyExplicitCurrentConfiguration(t *testing.T) {
	configured := platformTestAddress(t, 0x51)
	other := platformTestAddress(t, 0x52)

	// 当前 Params 中明确传入的地址按 Bech32 大小写等价语义匹配。
	require.True(t, IsConfiguredExecutorAddress(strings.ToUpper(configured), "  "+configured+"  "))
	require.False(t, IsConfiguredExecutorAddress(configured))
	require.False(t, IsConfiguredExecutorAddress(configured, "", other))
	require.False(t, IsConfiguredExecutorAddress("", configured))
}

func bytesOf(seed byte) []byte {
	payload := make([]byte, common.AddressLength)
	for index := range payload {
		payload[index] = seed
	}
	return payload
}
