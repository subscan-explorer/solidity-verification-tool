# Solidity Smart Contract Verification Tool

This tool allows you to verify Solidity smart contracts by comparing the bytecode on the blockchain with the recompiled
bytecode.

## Features

- Recompiles Solidity smart contracts using a specified compiler version.
- Compares the on-chain bytecode with the recompiled bytecode.
- Provides detailed error messages if verification fails.
- Preserves metadata settings such as `evmVersion` and `eofVersion` when recompiling.
- Polkadot revive(https://github.com/paritytech/revive) support.
- No dependency on external services or third-party libraries.

## Installation

Use Go 1.26.10, matching `go.mod`, CI, and `Dockerfile.local`. This includes the
`crypto/x509` certificate verification fix in
[GO-2026-6809](https://pkg.go.dev/vuln/GO-2026-6809). With gvm, select the
toolchain before running Go commands:

```sh
source ~/.gvm/scripts/gvm
gvm use go1.26.10
```

1. Clone the repository:
```sh
git clone https://github.com/subscan-explorer/solidity-verification-tool.git
```

2. Navigate to the project directory:

```sh
cd solidity-verification-tool
```

3. Install dependencies:

```sh
go mod tidy
```

## Usage

1. Start the server:

```sh
go run .
```

2. Send a POST request to `/verify` with the contract metadata and compiler version.
   If the contract was compiled for EOF, include `settings.eofVersion` in the metadata JSON.

```sh
curl -X POST -H "Content-Type: application/json" -d '{"metadata": {...}, "compilerVersion": "v0.8.26+commit.8a97fa7a","chain":46,"address":"xxxx"}' http://localhost:8081/verify
```

Example EOF metadata fragment:

```json
{
  "settings": {
    "evmVersion": "osaka",
    "eofVersion": 1
  }
}
```

## Solidity storage layouts

A successful EVM `POST /verify` can return `storageLayout` alongside `abi`, `contract_name` and the existing verification fields. Both outputs come from the contract whose bytecode matched, in the same compiler invocation. Callers should tolerate absent layouts, including on older servers. Mismatches and Revive results do not include EVM layouts.

### POST /storage-layout

Use the internal service endpoint to recover layouts for previously verified Solidity source code. It makes no chain or explorer calls and does not update verification status. Keep it behind the same private service boundary as the verifier. The handler uses no additional authentication headers.

```json
{
  "compilerVersion": "v0.8.30+commit.73712a01",
  "contractName": "Counter",
  "sourceCode": "contract Counter { uint256 counter; }",
  "settings": {"evmVersion": "cancun"}
}
```

- Supply the full 0.8.x release including commit and the exact contract name. The service uses its existing compiler cache and fetches missing releases. Compilers must support disabling import callbacks. The older 0.8.19 release supports flattened sources without imports.
- `sourceCode` accepts flattened text or a JSON-encoded map from path to source text. Use `settings.compilationTarget` or `path:Name` to disambiguate a multi-file contract. The optional settings also accept `remappings` and `evmVersion`. Only supplied source content is used. Source URLs and user output selections are ignored.
- One contract per request, no pagination. Limits are 6 MiB for the request, 2 MiB for source, 1,024 files and 512 KiB of compiler output. At most two layout-only requests run per process, with a 45-second total budget and five seconds for compilation.

A successful response contains solc's layout object. Storage entries describe a variable's path, slot, byte offset and type key. The type table describes encoding, byte width, members, mapping keys and values, or array elements. An empty storage array is valid.

```json
{
  "storageLayout": {
    "storage": [
      {"astId": 2, "contract": "Counter.sol:Counter", "label": "counter", "offset": 0, "slot": "0", "type": "t_uint256"}
    ],
    "types": {
      "t_uint256": {"encoding": "inplace", "label": "uint256", "numberOfBytes": "32"}
    }
  }
}
```

The service returns HTTP 400 for malformed or unsupported requests, 422 for unavailable compilers, invalid sources or ambiguous targets, and 503 when both layout slots are busy. Keep the previous verification on any failure. Retry transient failures later.

## Revive support

Building Solidity contracts for PolkaVM requires installing extra dependencies. To install revive, run the following command:

```sh
go run . download # if will auto download latest resolc binary in static folder
```

## Development

```sh
go test -mod=mod -v ./...
go vet ./...
make build
```

The compiler integration tests download amd64 solc binaries. ARM developers need
an amd64 execution environment to run these tests.

CI compiles `verification` with the Go version in `go.mod` before the production
`Dockerfile` packages it. `Dockerfile.local` compiles the service inside its Go
builder image. Updating the production Alpine base alone does not rebuild Go.

## License

This project is licensed under the MIT License.
