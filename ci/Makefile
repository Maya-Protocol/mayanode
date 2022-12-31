
all: builder runner

builder:
	docker build -t registry.gitlab.com/mayachain/thornode:builder-v3 -f Dockerfile.builder .

runner:
	docker build -t registry.gitlab.com/mayachain/thornode:runner-base-v1 -f Dockerfile.runner .

push-builder:
	docker push registry.gitlab.com/mayachain/thornode:builder-v3

push-runner:
	docker push registry.gitlab.com/mayachain/thornode:runner-base-v1
