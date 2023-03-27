#
# BASEChain
#

#
# Build

FROM registry.gitlab.com/mayachain/mayanode:builder-v3@sha256:987fa5e6f92caefa1ea928e1fbb32077f08e1f695a9e0f0df655d55e2d52f424 as build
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

#
# Main
#
FROM registry.gitlab.com/mayachain/mayanode:runner-base-v1@sha256:8fc433efa3e853b59cafe920654705e37c94228ae99cba6892933a61594c11f3
# Copy the compiled binaries over.
COPY --from=build /go/bin/generate /go/bin/mayanode /go/bin/bifrost /usr/bin/

COPY build/scripts /scripts

# default to mainnet
ARG TAG=mainnet
ENV NET=$TAG

# default to fullnode
CMD ["/scripts/fullnode.sh"]
