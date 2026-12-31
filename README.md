# OR Chain

OR Chain is a Cosmos SDK blockchain with Ethereum-compatible transactions and JSON-RPC through Cosmos EVM. The node executable is `originsd`. Its native asset is OR, with 10¹⁸ `uor` per OR.

## Build the node

Install Go 1.26.11 or later, a C compiler for CGO, Git, Make, Python 3 and `patch`. Run these commands from the repository root.

```sh
make build
./build/originsd version
```

The Makefile applies the [RPC patch](deploy/patches/cosmos-evm-v0.7.3-rpc.patch) to a temporary copy of Cosmos EVM v0.7.4. It leaves the shared Go module cache unchanged. Use the Makefile for builds and tests so both use the same RPC implementation.

## Test and regenerate interfaces

```sh
make test
python3 -B scripts/test_evm_rpc_build.py
```

Generated Go types and the [OpenAPI schema](docs/static/openapi.json) are checked in. After editing a definition in [proto/orchain](proto/orchain), run `make proto-gen` with Ignite CLI v29 installed. To refresh the [EVM precompile metadata](docs/integration/precompiles.json), run the following command.

```sh
go run ./scripts/export-precompile-metadata.go > docs/integration/precompiles.json
```

## Source map

| Path | Responsibility |
| --- | --- |
| [cmd/originsd](cmd/originsd) | Node commands, genesis generation and validation |
| [app](app) | Module registration, transaction processing, EVM and IBC |
| [x/ortokenomics](x/ortokenomics) | Issuance, fees and staking policy |
| [x/registry](x/registry) | Agent and workflow registration and pricing |
| [x/run](x/run) | Spending authorizations, usage and settlement |
| [x/resource](x/resource) | Resource listings, leases and payments |
| [precompiles/origins](precompiles/origins) | EVM interfaces to native modules |

## Development network and governance

[config.yml](config.yml) is an Ignite template for `origins-dev-2`. Before initializing a development network, [configure the three genesis roles](docs/development.md) in a private copy. The shared template leaves all three addresses empty. The [mainnet test fixture](cmd/originsd/cmd/testdata/mainnet.yaml) also leaves wallet fields empty.

The protocol administrator can update parameters, pause rewards and schedule or cancel software upgrades. A change of administrator requires nomination and acceptance. Validators install node software independently. Community and group governance writes are disabled. Run and Resource operators have separate application roles.

## License

[Apache License 2.0](LICENSE). See [NOTICE](NOTICE) for upstream attribution.
