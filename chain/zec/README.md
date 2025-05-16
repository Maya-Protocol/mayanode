# Maya ZEC Lib

This library provides the necessary functionality for Bifrost to interact with the Zcash blockchain. It uses Rust for core Zcash operations (via zcash_primitives and related crates) and exposes a Go API via UniFFI bindings.

## Architecture

This is a hybrid Rust/Go implementation:

- **Go Frontend**: Implements the `UTXOClient` interface to integrate with Bifrost
- **Rust Backend**: Handles core Zcash transaction building and signing logic
- **UniFFI Bridge**: Provides cross-language interoperability between Go and Rust

## Features

- Support for transparent Zcash addresses
- Transaction building and signing with proper Zcash consensus rules
- ZIP-317 fee calculation
- Output Viewing Key (OVK) generation for transaction verification
- Compatible with Maya Protocol's Threshold Signature Scheme (TSS)

## Current Limitations

- Only transparent Zcash addresses are currently supported
- Shielded transactions (Sapling/Orchard) are not yet supported, though some code infrastructure exists

## Requirements

1. Install [go-1.22.1](https://go.dev/doc/manage-install) or later
2. Install [cargo/rust](https://doc.rust-lang.org/cargo/getting-started/installation.html)
3. Install [`uniffi-bindgen-go`](https://github.com/NordSecurity/uniffi-bindgen-go?tab=readme-ov-file#how-to-install)

```bash
cargo install uniffi-bindgen-go --git https://github.com/NordSecurity/uniffi-bindgen-go --tag v0.2.0+v0.25.0
```

## Building

```bash
./build.sh
```

This script compiles the Rust library and generates Go bindings that are used by the Bifrost Zcash client.

## Key Components

- **interface.udl**: UniFFI interface definition
- **tx.rs**: Zcash transaction handling logic
- **addr.rs**: Address validation and encoding
- **network.rs**: Network parameter definitions
- **error.rs**: Error type definitions
- **config.rs**: Configuration for provers and loggers
