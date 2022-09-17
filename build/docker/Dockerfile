#
# THORChain
#

#
# Build
#
FROM registry.gitlab.com/mayachain/thornode:builder-v1@sha256:9b763f3b8053fc7d0c937368e1f9911f36198dc123556aeac114aba586969f3a as build

ENV GOBIN=/go/bin
ENV GOPATH=/go
ENV CGO_ENABLED=0
ENV GOOS=linux

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TAG=mainnet
ARG NET=mainnet
RUN make install
RUN make tools

#
# Main
#
FROM registry.gitlab.com/mayachain/thornode:runner-base-v1@sha256:c60d1289772ddac3658bb6ec2ff042cb146642d7b69924d4e5fe7a8b8f77701e
# Copy the compiled binaries over.
COPY --from=build /go/bin/pubkey2address /go/bin/generate /go/bin/thornode /go/bin/bifrost /usr/bin/

COPY build/scripts /scripts

# default to mainnet
ARG TAG=mainnet
ENV NET=$TAG

# default to fullnode
CMD ["/scripts/fullnode.sh"]
