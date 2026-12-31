# 构建包装器黑盒检查：保留调用者选项和退出码，禁止修改模块缓存或覆盖已有依赖配置。
import hashlib
import json
import os
import pathlib
import subprocess
import sys
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]
WRAPPER = ROOT / 'scripts/evm-rpc-go.py'


class RPCBuildTests(unittest.TestCase):
    def invoke(self, *command, flags='-mod=readonly'):
        environment = dict(os.environ, GOFLAGS=flags)
        return subprocess.run([sys.executable, str(WRAPPER), *command], cwd=ROOT,
                              env=environment, text=True, capture_output=True)

    def test_preserves_flags_and_module_cache(self):
        # 子进程真实读取生效的模块替换，同时核对原模块缓存与项目依赖文件未被修改。
        module = json.loads(subprocess.check_output(['go', 'list', '-m', '-json', 'github.com/cosmos/evm'], cwd=ROOT, text=True))
        originals = [ROOT / 'go.mod', ROOT / 'go.sum'] + [pathlib.Path(module['Dir']) / x for x in
            ['rpc/namespaces/ethereum/web3/api.go', 'x/vm/keeper/state_transition.go']]
        before = {str(p): hashlib.sha256(p.read_bytes()).hexdigest() for p in originals}
        child = """import json,os,shlex,subprocess
flags=shlex.split(os.environ['GOFLAGS'])
module=json.loads(subprocess.check_output(['go','list','-m','-json','github.com/cosmos/evm'],text=True))
print(json.dumps({'flags':flags,'module':module}))
"""
        result = self.invoke(sys.executable, '-c', child)
        self.assertEqual(result.returncode, 0, result.stderr)
        value = json.loads(result.stdout)
        self.assertIn('-mod=readonly', value['flags'])
        self.assertEqual(value['module']['Version'], 'v0.7.4')
        self.assertNotEqual(value['module']['Replace']['Dir'], module['Dir'])
        for name, digest in before.items():
            self.assertEqual(hashlib.sha256(pathlib.Path(name).read_bytes()).hexdigest(), digest)

    def test_returns_child_failure(self):
        # 编译或测试失败必须透传给发布入口，不能继续发布一个旧二进制。
        result = self.invoke(sys.executable, '-c', 'raise SystemExit(7)')
        self.assertEqual(result.returncode, 7, result.stderr)

    def test_rejects_existing_overlay(self):
        # 静默覆盖调用者 overlay 会丢失另一份修复，所以应在执行任何目标命令前拒绝冲突。
        result = self.invoke(sys.executable, '-c', 'print("CHILD_RAN")',
                             flags='-mod=readonly -overlay=/does-not-exist.json')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('overlay', result.stderr)
        self.assertNotIn('CHILD_RAN', result.stdout)

    def test_rejects_existing_modfile(self):
        # 原调用者已经替换依赖时必须中止，不能让临时 modfile 丢失其他修复。
        result = self.invoke(sys.executable, '-c', 'print("CHILD_RAN")',
                             flags='-modfile=/does-not-exist.mod')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('modfile', result.stderr)
        self.assertNotIn('CHILD_RAN', result.stdout)


if __name__ == '__main__':
    unittest.main()
