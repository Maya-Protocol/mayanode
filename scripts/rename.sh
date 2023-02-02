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
  rg BASEChain -l | xargs sed -i 's@BASEChain@BASEChain@g'
  rg BaseNative -l | xargs sed -i 's@BaseNative@BaseNative@g'
  rg BaseAsset -l | xargs sed -i 's@BaseAsset@BaseAsset@g'
}

rename_imports
rename_definitions
