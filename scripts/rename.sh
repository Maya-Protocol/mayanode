#!/bin/bash

# Check if ripgrep and git are installed
if ! hash rg 2>/dev/null; then
  echo "ripgrep is not installed"
  echo "Check https://github.com/BurntSushi/ripgrep"
  exit
fi

rename_imports() {
  rg gitlab.com.thorchain/thornode -l | xargs sed -i 's@gitlab.com/mayachain/thornode@gitlab.com/mayachain/thornode@g'
}

rename_definitions() {
  rg THORChain -g '!scripts/*' -g '!*loadchains.go' -g '!common/chain.go' -l | xargs sed -i 's@THORChain@BASEChain@g'
  rg RuneNative -g '!scripts/*' -l | xargs sed -i 's@RuneNative@BaseNative@g'
  rg RuneAsset -g '!scripts/*' -l | xargs sed -i 's@RuneAsset@BaseAsset@g'
  rg GetRandomTHORAddress -l | xargs sed -i 's@GetRandomTHORAddress@GetRandomBaseAddress@g'
}

rename_tokens() {
  rg Rune67CAsset -l | xargs sed -i 's@Rune67CAsset@BNBAsset@g'
}

rename_imports
# rename_definitions
