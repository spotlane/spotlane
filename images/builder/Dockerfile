FROM hashicorp/packer:light-1.16.3@sha256:c121d98042d4a720a8028cf077aeb66f22cffaa2db26bcfaf17050ae39d859c0 AS azcli

ARG AZURE_CLI_VERSION=2.94.1
RUN apk add --no-cache python3 py3-pip gcc musl-dev python3-dev libffi-dev openssl-dev cargo linux-headers \
    && python3 -m venv /opt/az \
    && /opt/az/bin/pip install --no-cache-dir "azure-cli==${AZURE_CLI_VERSION}" \
    && /opt/az/bin/az version --output none

FROM hashicorp/packer:light-1.16.3@sha256:c121d98042d4a720a8028cf077aeb66f22cffaa2db26bcfaf17050ae39d859c0

COPY --from=azcli /opt/az /opt/az
RUN apk add --no-cache bash ca-certificates coreutils curl jq python3 aws-cli \
    && ln -s /opt/az/bin/az /usr/local/bin/az \
    && addgroup -S -g 10001 spotlane \
    && adduser -S -D -H -u 10001 -G spotlane -h /home/spotlane spotlane \
    && install -d -o 10001 -g 10001 /home/spotlane /work

ENV PACKER_PLUGIN_PATH=/opt/spotlane/plugins \
    PACKER_CONFIG_DIR=/home/spotlane/.packer.d \
    CHECKPOINT_DISABLE=1 \
    SPOTLANE_IMAGES_ROOT=/opt/spotlane/images \
    SPOTLANE_BIN_DIR=/opt/spotlane/bin \
    SPOTLANE_WORK_DIR=/work \
    HOME=/home/spotlane

COPY images/packer /opt/spotlane/images/packer
COPY images/scripts /opt/spotlane/images/scripts
COPY images/vars /opt/spotlane/images/vars
COPY images/builder/run.sh /opt/spotlane/run.sh

RUN packer init /opt/spotlane/images/packer \
    && chmod -R a+rX /opt/spotlane

ARG VERSION=dev
COPY dist/build/spotlane-${VERSION}-linux-amd64/spotlane /opt/spotlane/bin/spotlane-linux-amd64
COPY dist/build/spotlane-${VERSION}-linux-arm64/spotlane /opt/spotlane/bin/spotlane-linux-arm64
COPY dist/build/spotlane-${VERSION}-windows-amd64/spotlane.exe /opt/spotlane/bin/spotlane-windows-amd64.exe
ENV SPOTLANE_VERSION=${VERSION}

USER 10001:10001
WORKDIR /work
ENTRYPOINT ["/opt/spotlane/run.sh"]
