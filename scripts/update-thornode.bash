#!/bin/bash

rename_imports() {
  rg gitlab.com.thorchain/thornode -l | xargs sed -i 's@gitlab.com/mayachain/thornode@gitlab.com/mayachain/thornode@g'
}
rename_definitions() {
  rg THORChain -l | xargs sed -i 's@THORChain@BASEChain@g'
  rg BaseNative -l | xargs sed -i 's@BaseNative@BaseNative@g'
}

# Check if ripgrep and git are installed
if ! hash rg 2>/dev/null; then
  echo "ripgrep is not installed"
  echo "Check https://github.com/BurntSushi/ripgrep"
  exit
fi

# Check if local update-thornode branch already exists
if git show-ref --verify --quiet refs/heads/update-thornode; then
  git branch -D update-thornode
fi

# Check if there are uncommited changes
if ! git diff-index --quiet HEAD; then
  echo "You have uncommited changes, commit or stash them before updating"
  exit
fi

git remote add thorchain git@gitlab.com:thorchain/thornode.git
git fetch thorchain develop
git branch update-thornode thorchain/develop
git checkout update-thornode
git remote rm thorchain

# Translate
rename_imports
rename_definitions

# Commit
git add -A
git commit -m "Update thornode: $(git --no-pager show --oneline)"
git merge develop
