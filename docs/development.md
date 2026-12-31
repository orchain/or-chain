# Development network configuration

The shared [Ignite configuration](../config.yml) defines the development chain ID, validator stakes, commission rates and balances. It contains no privileged account addresses. The node checks these roles when it validates genesis.

## Configure an isolated development network

1. Create three separate development accounts in a wallet you control. Use public `origins1…` addresses for this network only. Keep signing keys and recovery phrases in the wallet.
2. Copy the template with `cp config.yml config.local.yml`. Git ignores this local file.
3. In the copy, set the following fields under `genesis.app_state` to the corresponding public addresses.

| Field | Role |
| --- | --- |
| `ortokenomics.admin` | Protocol administration and upgrade scheduling |
| `run.params.default_run_operator` | Run execution and usage reporting |
| `resource.params.default_resource_operator` | Resource operations and lease management |

4. On an isolated development host, run `ignite chain serve --config config.local.yml` with Ignite CLI v29. Some development services bind to all interfaces. Restrict network access to that host.

These fields initialize a new network. Editing the template does not change roles on an existing chain. The administrator can nominate a successor, who must accept the role. Validators still install scheduled upgrades themselves.

The tests generate their own identities. Running `make test` does not require a local configuration or access to a wallet.

## Dependency checks

The [exception list](../security/vulnerability-policy.json) starts empty. The separate `make verify-vulnerabilities` target rejects findings without an active, documented exception. The regular `make test` target runs Go vet and unit tests.
