#!/usr/bin/env bash
# Prepare the Wazuh 5.0.0 single-host integration profile from official,
# versioned sources. Generated credentials, private keys and CA material stay
# under deploy/extensions/wazuh and are ignored by Git.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WORK="${ROOT}/wazuh"
VERSION="5.0.0"
RUNTIME="${ROOT}/.runtime/wazuh-docker-${VERSION}"
ARCHIVE="${ROOT}/.runtime/wazuh-docker-${VERSION}.tar.gz"

for command in curl tar bash; do
  command -v "${command}" >/dev/null || { echo "Missing required command: ${command}" >&2; exit 1; }
done
if [[ "$(uname -s)" != "Linux" ]]; then
  echo "Wazuh certificate preparation requires a Linux host." >&2
  exit 1
fi

mkdir -p "${ROOT}/.runtime" "${WORK}/config"
if [[ ! -x "${RUNTIME}/tools/utils/deployment/certificates-conf.sh" ]]; then
  curl -fsSL "https://github.com/wazuh/wazuh-docker/archive/refs/tags/v${VERSION}.tar.gz" -o "${ARCHIVE}"
  mkdir -p "${RUNTIME}"
  tar -xzf "${ARCHIVE}" -C "${RUNTIME}" --strip-components=1
fi
if [[ ! -f "${WORK}/wazuh-certs-tool.sh" ]]; then
  curl -fsSL "https://packages.wazuh.com/production/5.x/installation-assistant/wazuh-certs-tool-${VERSION}.sh" -o "${WORK}/wazuh-certs-tool.sh"
fi
cp "${WORK}/config/certs.yml" "${WORK}/config.yml"

cd "${WORK}"
if [[ ! -f config/root-ca/certs/root-ca.pem ]]; then
  if [[ "$(id -u)" -ne 0 ]]; then
    echo "Run this preparation with sudo -E so certificate ownership matches the Wazuh containers." >&2
    exit 1
  fi
  bash "${RUNTIME}/tools/utils/deployment/certificates-conf.sh" --cert --copy --priv
fi
if [[ ! -f config/credentials/indexer.env || ! -f config/credentials/manager.env || ! -f config/credentials/dashboard.env ]]; then
  bash "${RUNTIME}/tools/utils/deployment/credentials-conf.sh"
fi

echo "Wazuh ${VERSION} certificates and credentials are ready under ${WORK}/config."
echo "Do not regenerate credentials after the stack has started."
