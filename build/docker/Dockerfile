#
# THORChain
#

#
# Build
#
FROM registry.gitlab.com/mayachain/thornode:builder-v1@sha256:0ffb0457f92e1d4029b25aa9263695035e8d25811e446ac83bffcb64b60e5784 as build

ENV GOBIN=/go/bin
ENV GOPATH=/go
ENV CGO_ENABLED=0
ENV GOOS=linux

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TAG=mainnet
RUN make install

#
# Main
#
FROM registry.gitlab.com/mayachain/thornode:runner-base-v1@sha256:948c0173514ebbfbec1ec82119454662767e5b90e9d9e56fadda7f559e488c8d
# Copy the compiled binaries over.
COPY --from=build /go/bin/generate /go/bin/thornode /go/bin/bifrost /usr/bin/

COPY build/scripts /scripts

# default to mainnet
ARG TAG=mainnet
ENV NET=$TAG

# default to fullnode
CMD ["/scripts/fullnode.sh"]
