package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWriteSecretFileUsesOwnerOnlyPermissions(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "validator0", "key_seed.json")

	require.NoError(t, writeSecretFile(path, filepath.Dir(path), []byte(`{"secret":"test mnemonic"}`)))
	info, err := os.Stat(path)
	require.NoError(t, err)
	// multi-node 文件包含验证人助记词，不能继承普通 gentx/config 的 0644 权限让同机其它用户读取。
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestWriteSecretFileDoesNotOverwriteExistingPath(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "key_seed.json")
	require.NoError(t, os.WriteFile(path, []byte("existing"), 0o600))

	// O_EXCL 语义同时阻止重复运行覆盖旧助记词，也阻止预先放置同名符号链接把秘密写到目录外。
	require.Error(t, writeSecretFile(path, directory, []byte("replacement")))
	contents, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "existing", string(contents))
}
