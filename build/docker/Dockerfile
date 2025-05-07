#
# BASEChain
#

#
# Build
FROM registry.gitlab.com/mayachain/mayanode:builder-v7@sha256:5b01c816f40948929682490006bae7d03eea11d7e9c04670dd5aa0c71f47d434 AS build

ENV GOBIN=/go/bin
ENV GOPATH=/go
ENV GOOS=linux

# Radix Engine Toolkit (RET) requires a native library to work.
# This complicates the build a little, because our current "build" image is based on Debian,
# with a standard GNU libc implementation (`glibc`), while our runtime image is based on Alpine,
# which uses `musl` libc.
# There are a few options to get around this, but what seems to work reasonably well for now is to:
# 1. Build on Debian, but link against musl (compile with `musl-gcc`). This requires us to install
#    `musl-tools` and linux headers, which we additionally need to symlink to musl's include path.
# 2. Add a glibc compatibility package on Alpine (`gcompat`), which provides the GNU libc libraries
#    that a (precompiled) Radix library requires.
#
# At some point we might consider alternative solutions, which include:
# - use a `glibc`-based image to run the application
# - recompile Radix native library against `musl` and use that instead of the one compiled against `glibc`
# - use a `musl`-based image (Alpine?) to build the application, so that we don't have to install it separately,
#   as we currently do on a Debian-based image
#
# References:
# https://megamorf.gitlab.io/2019/09/08/alpine-go-builds-with-cgo-enabled/
# https://github.com/golang/go/issues/59305
# https://gitlab.alpinelinux.org/alpine/aports/-/issues/14846
#

# Enable CGO and specify the Radix library path
ENV CGO_ENABLED=1
ENV CGO_LDFLAGS="-L/usr/lib -lradix_engine_toolkit_uniffi"

WORKDIR /app

# Copy Radix Engine Toolkit (RET) native lib
COPY ./lib/libradix_engine_toolkit_uniffi.so /usr/lib

COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TAG=mainnet
ARG NET=mainnet

# Note the use of musl-gcc here. See the comments above.
RUN CC=musl-gcc make install

#
# Main
#
FROM registry.gitlab.com/mayachain/mayanode:runner-base-v2@sha256:6045f2dbe579765ca842d3626dffc8be1b555b8efab46de75f6c4c43ea500e11
# Copy the compiled binaries over.
COPY --from=build /go/bin/generate /go/bin/mayanode /go/bin/bifrost /usr/bin/

COPY build/scripts /scripts

# Copy Radix Engine Toolkit (RET) native lib
# NOTE: Maya binaries have been compiled against musl, but
# Radix native lib still requires glibc (specifically ld-linux-x86-64.so.2).
# So the app requires glibc-compatible libraries: `build-base` and `gcompat` on alpine
# (which are already included in the base runner image).
# See the comment at the beginning of this file.
#
# At some point we might switch to a Radix lib compiled against musl -
# this shouldn't be needed anymore then.
COPY ./lib/libradix_engine_toolkit_uniffi.so /lib

# TODO(radix): remove once the base runner image is updated
RUN pip3 uninstall --break-system-packages -y requests radix-engine-toolkit web3 urllib3
RUN pip3 install --break-system-packages --no-cache-dir requests==2.32.3 urllib3==2.2.2 web3==6.20.1 radix-engine-toolkit==2.1.1

# default to mainnet
ARG TAG=mainnet
ENV NET=$TAG

# default to fullnode
CMD ["/scripts/fullnode.sh"]
