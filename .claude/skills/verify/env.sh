#!/usr/bin/env bash
# Usage: source env.sh "$@"   First line of verify.sh and of common.sh.
# Runs the calling script again with a known environment: every variable and
# exported function of the caller is removed, except the names kept below.
# Only names go on the command line of env, never values.
set +o posix
if [ "${VERIFY_SKILL_ENV:-}" != clean ]; then
  drop=(-u SHELLOPTS)
  listed=no
  while IFS= read -r -d '' pair; do
    listed=yes
    case ${pair%%=*} in
      ''|PATH|HOME|TMPDIR|USER|LOGNAME|SHELL|TERM|GO_BIN|REFERENCE|AJV_MODULES|EVIDENCE) ;;
      GOPATH|GOMODCACHE|GOPROXY|GOPRIVATE|GONOPROXY|GONOSUMDB|GOSUMDB|SSH_AUTH_SOCK|XDG_CONFIG_HOME) ;;
      http_proxy|https_proxy|no_proxy|HTTP_PROXY|HTTPS_PROXY|NO_PROXY) ;;
      SSL_CERT_FILE|SSL_CERT_DIR|NODE_EXTRA_CA_CERTS) ;;
      *) drop+=(-u "${pair%%=*}");;
    esac
  done < <(env -0)
  # Without the list nothing would be removed, so stop instead of running in the caller's environment.
  [ "$listed" = yes ] || { echo 'FAIL env -0 printed nothing: the reset needs an env with -0 and -u' >&2; exit 2; }
  exec env "${drop[@]}" VERIFY_SKILL_ENV=clean LC_ALL=C "$BASH" "$0" "$@"
fi
