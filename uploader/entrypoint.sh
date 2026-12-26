#!/usr/bin/env bash
set -euo pipefail

TIMESTAMP=$(date -u +"%Y%m%dT%H%M%SZ")
DUMP_DIR="/tmp/dumps"
mkdir -p "${DUMP_DIR}"

echo "[dump-operator] Starting dump: runtime=${RUNTIME}, type=${DUMP_TYPE}, pod=${POD_NAME}"

if [[ "${RUNTIME}" == "dotnet" ]]; then
  PID=$(pgrep -f "dotnet" | head -n 1 || true)
  if [[ -z "${PID}" ]]; then
    echo "ERROR: Could not find dotnet process" >&2
    exit 1
  fi
  TOOL_ROOT="/proc/${PID}/root"
  case "${DUMP_TYPE}" in
    heap|full)
      DUMP_FILE="${DUMP_DIR}/${POD_NAME}-${TIMESTAMP}.netdump"
      "${TOOL_ROOT}/tools/dotnet-dump" collect -p "${PID}" -o "${DUMP_FILE}"
      ;;
    gcdump)
      DUMP_FILE="${DUMP_DIR}/${POD_NAME}-${TIMESTAMP}.gcdump"
      "${TOOL_ROOT}/tools/dotnet-gcdump" collect -p "${PID}" -o "${DUMP_FILE}"
      ;;
    *)
      echo "ERROR: Unsupported dotnet dumpType: ${DUMP_TYPE}" >&2
      exit 1
      ;;
  esac
elif [[ "${RUNTIME}" == "java" ]]; then
  PID=$(pgrep -f "java" | head -n 1 || true)
  if [[ -z "${PID}" ]]; then
    echo "ERROR: Could not find java process" >&2
    exit 1
  fi
  TOOL_ROOT="/proc/${PID}/root"
  case "${DUMP_TYPE}" in
    heap|full)
      DUMP_FILE="${DUMP_DIR}/${POD_NAME}-${TIMESTAMP}.hprof"
      "${TOOL_ROOT}/usr/bin/jcmd" "${PID}" GC.heap_dump "${DUMP_FILE}"
      ;;
    thread)
      DUMP_FILE="${DUMP_DIR}/${POD_NAME}-${TIMESTAMP}.threads.txt"
      "${TOOL_ROOT}/usr/bin/jcmd" "${PID}" Thread.print > "${DUMP_FILE}"
      ;;
    jfr)
      DUMP_FILE="${DUMP_DIR}/${POD_NAME}-${TIMESTAMP}.jfr"
      "${TOOL_ROOT}/usr/bin/jcmd" "${PID}" JFR.dump filename="${DUMP_FILE}"
      ;;
    *)
      echo "ERROR: Unsupported java dumpType: ${DUMP_TYPE}" >&2
      exit 1
      ;;
  esac
else
  echo "ERROR: Unsupported runtime: ${RUNTIME}" >&2
  exit 1
fi

FILENAME=$(basename "${DUMP_FILE}")
echo "[dump-operator] Captured dump: ${DUMP_FILE}"

if [[ "${STORAGE_TYPE}" == "s3" || "${STORAGE_TYPE}" == "rook-ceph" ]]; then
  REMOTE_KEY="${S3_PREFIX:-}${FILENAME}"
  EXTRA_ARGS=()
  if [[ -n "${S3_ENDPOINT:-}" ]]; then
    EXTRA_ARGS+=(--endpoint-url "${S3_ENDPOINT}")
  fi
  if [[ -n "${S3_REGION:-}" ]]; then
    EXTRA_ARGS+=(--region "${S3_REGION}")
  fi
  aws "${EXTRA_ARGS[@]}" s3 cp "${DUMP_FILE}" "s3://${S3_BUCKET}/${REMOTE_KEY}"
  echo "s3://${S3_BUCKET}/${REMOTE_KEY}" > /dev/termination-log
elif [[ "${STORAGE_TYPE}" == "sftp" ]]; then
  REMOTE_PATH="${SFTP_PATH%/}/${FILENAME}"
  if [[ -n "${SSH_PRIVATE_KEY:-}" ]]; then
    KEY_FILE="/tmp/id_sftp"
    printf '%s\n' "${SSH_PRIVATE_KEY}" > "${KEY_FILE}"
    chmod 600 "${KEY_FILE}"
    sftp -P "${SFTP_PORT:-22}" -i "${KEY_FILE}" -o StrictHostKeyChecking=no "${SFTP_USER}@${SFTP_HOST}" <<EOF
put ${DUMP_FILE} ${REMOTE_PATH}
EOF
    rm -f "${KEY_FILE}"
  else
    sshpass -p "${SFTP_PASSWORD}" sftp -P "${SFTP_PORT:-22}" -o StrictHostKeyChecking=no "${SFTP_USER}@${SFTP_HOST}" <<EOF
put ${DUMP_FILE} ${REMOTE_PATH}
EOF
  fi
  echo "sftp://${SFTP_HOST}:${SFTP_PORT:-22}${REMOTE_PATH}" > /dev/termination-log
fi

rm -f "${DUMP_FILE}"
echo "[dump-operator] Upload complete and local dump cleaned up."
