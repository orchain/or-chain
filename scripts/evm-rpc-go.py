#!/usr/bin/env python3
"""在临时 Cosmos EVM 副本应用最小 RPC 补丁，再执行构建命令；不修改共享模块缓存。"""
import json
import os
import pathlib
import shlex
import shutil
import subprocess
import sys
import tempfile

ROOT = pathlib.Path(__file__).resolve().parents[1]
# 保留现有补丁文件的历史出处，v0.7.4 中涉及的代码已验证可用零模糊匹配应用。
PATCH = ROOT / 'deploy/patches/cosmos-evm-v0.7.3-rpc.patch'
EVM_VERSION = 'v0.7.4'


def main():
    # 不覆盖调用者的依赖配置；否则可能丢掉另一份补丁或发布未经验证的依赖组合。
    arguments = sys.argv[1:]
    flags = shlex.split(os.environ.get('GOFLAGS', ''))
    if not arguments or any(x.split('=', 1)[0] in ['-overlay', '-modfile'] for x in flags + arguments):
        raise ValueError('需要目标命令，且不得同时提供其他 Go overlay 或 modfile')
    module = json.loads(subprocess.check_output(
        ['go', 'list', '-m', '-json', 'github.com/cosmos/evm'], cwd=ROOT, text=True))
    if module.get('Version') != EVM_VERSION or module.get('Replace'):
        raise ValueError(f'RPC 补丁只支持未替换的 Cosmos EVM {EVM_VERSION}；升级依赖后必须重新验收')
    if 'Dir' not in module:
        module = json.loads(subprocess.check_output(
            ['go', 'mod', 'download', '-json', f'github.com/cosmos/evm@{EVM_VERSION}'], cwd=ROOT, text=True))
    source = pathlib.Path(module['Dir'])
    cache = ROOT / '.cache/evm-rpc-build'
    cache.mkdir(parents=True, exist_ok=True)
    # Go 禁止 overlay 修改模块缓存中的文件，因此复用项目既有的“源码副本 + 临时 modfile”方式。
    # 每次调用独占目录，避免并发 test/build 互相覆盖；子命令结束后删除，原模块摘要保持不变。
    with tempfile.TemporaryDirectory(dir=cache) as directory:
        work = pathlib.Path(directory)
        patched = work / 'evm'
        shutil.copytree(source, patched, copy_function=shutil.copyfile)
        # copytree 保留模块目录的只读权限，只对副本赋写权限以便 patch 原子替换文件。
        for directory, _, _ in os.walk(patched):
            os.chmod(directory, 0o700)
        # 禁止 fuzz 猜测应用位置；上游源码不匹配时直接中止，不生成看似成功的旧二进制。
        subprocess.run(['patch', '--batch', '--fuzz=0', '-p1', '-d', str(patched), '-i', str(PATCH)],
                       check=True, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        modfile = work / 'origins.mod'
        modfile.write_text((ROOT / 'go.mod').read_text() + '\nreplace github.com/cosmos/evm => ' + json.dumps(str(patched)) + '\n')
        (work / 'origins.sum').write_bytes((ROOT / 'go.sum').read_bytes())
        environment = dict(os.environ)
        environment['GOFLAGS'] = shlex.join(flags + ['-modfile=' + str(modfile)])
        return subprocess.run(arguments, cwd=ROOT, env=environment).returncode


if __name__ == '__main__':
    try:
        raise SystemExit(main())
    except (ValueError, OSError, subprocess.CalledProcessError) as error:
        # 只输出构建元数据与补丁错误；不读取或输出节点运行环境、钱包或服务器配置。
        print('EVM RPC 构建中止：' + str(error), file=sys.stderr)
        if isinstance(error, subprocess.CalledProcessError) and error.stderr:
            print(error.stderr, file=sys.stderr)
        raise SystemExit(2)
