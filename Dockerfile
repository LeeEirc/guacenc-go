FROM --platform=$BUILDPLATFORM golang:1.27.4-bookworm AS builder
ARG TARGETARCH
RUN apt-get update && apt-get install -y --no-install-recommends \
    cmake ninja-build pkg-config xz-utils curl jq python3-venv ca-certificates \
    && rm -rf /var/lib/apt/lists/*
RUN python3 -m venv /opt/meson && /opt/meson/bin/pip install --no-cache-dir meson==1.12.1
ENV PATH="/opt/meson/bin:/opt/zig:${PATH}"
COPY libguacenc/deps.lock.json /tmp/deps.lock.json
RUN version=$(jq -r .zig /tmp/deps.lock.json) \
    && platform="$(uname -m)-linux" \
    && curl -fsSL --retry 3 https://ziglang.org/download/index.json -o /tmp/zig-index.json \
    && url=$(jq -r --arg v "$version" --arg p "$platform" '.[$v][$p].tarball' /tmp/zig-index.json) \
    && checksum=$(jq -r --arg v "$version" --arg p "$platform" '.[$v][$p].shasum' /tmp/zig-index.json) \
    && curl -fsSL --retry 3 "$url" -o /tmp/zig.tar.xz \
    && echo "$checksum  /tmp/zig.tar.xz" | sha256sum --check \
    && mkdir -p /opt/zig \
    && tar -xf /tmp/zig.tar.xz --strip-components=1 -C /opt/zig \
    && rm /tmp/zig.tar.xz
WORKDIR /src
COPY go.mod CMakeLists.txt CMakePresets.json LICENSE ./
COPY cmake ./cmake
COPY docs/encoder/README.md ./docs/encoder/README.md
COPY libguacenc ./libguacenc
RUN cmake --preset "linux-${TARGETARCH}" \
    && cmake --build --preset "linux-${TARGETARCH}" --target native --parallel 4
COPY cmd ./cmd
COPY internal ./internal
COPY tests/data ./tests/data
COPY README.md ./
RUN cmake --build --preset "linux-${TARGETARCH}" --parallel 4 \
    && cmake --install "build/cmake/linux-${TARGETARCH}" --prefix /out \
    && mkdir -p /out/tmp \
    && chmod 1777 /out/tmp

FROM scratch AS frames
COPY --from=builder /out/bin/guacenc /guacenc
COPY --from=builder /out/share/licenses/guacenc /licenses
COPY --from=builder /out/tmp /tmp
ENTRYPOINT ["/guacenc"]
CMD ["help"]

FROM debian:bookworm-slim AS video
RUN apt-get update && apt-get install -y --no-install-recommends ffmpeg ca-certificates \
    && rm -rf /var/lib/apt/lists/*
COPY --from=builder /out/bin/guacenc /usr/local/bin/guacenc
COPY --from=builder /out/share/licenses/guacenc /usr/share/licenses/guacenc
ENTRYPOINT ["guacenc"]
CMD ["help"]
