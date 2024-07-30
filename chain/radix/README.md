# Building and publishing the router component on Radix

## Dev environment setup

Please follow the guide here: https://docs.radixdlt.com/v1/docs/getting-rust-scrypto for setting up.

Once done, `scrypto` binary should be accessible.

## Building the package

Run `scrypto build` to build a package containing the Maya Router Blueprint.

This should generate two files in `target/wasm32-unknown-unknown/release`:

- `maya_router.wasm`
- `maya_router.rpd`

both are needed for deployment.

## Deploying the package

The most straightforward way to deploy is via the Developer Console: https://console.radixdlt.com/deploy-package.

1. Connect your Radix Wallet using the button in the top right corner (this wallet will send the transaction and pay the transaction fee)
2. Upload both files (`maya_router.wasm` and `maya_router.rpd`) using the UI
3. Set "Owner role" and "Owner role updatable" to "None"
4. Submit the transaction, confirming it in the Radix Wallet

## Instantiating a component

Once the package deployment transaction has been submitted, it can be viewed in the explorer: https://dashboard.radixdlt.com/

The receipt should contain the address of the newly deployed package (package_rdx1...).

To submit a transaction that instantiates a component (of a blueprint included in the deployed package) navigate to https://console.radixdlt.com/transaction-manifest

and submit the following manifest (don't forget to replace "package_rdx1..." with an actual address obtained in the previous step):

```bash
CALL_FUNCTION Address("package_rdx1...") "MayaRouter" "instantiate";
```

Similarly, the receipt (obtainable via the explorer) will contain an address of a newly created router component (component_rdx1...).

The component is now ready for use.
