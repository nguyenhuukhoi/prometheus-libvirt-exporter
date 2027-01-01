#!/usr/bin/env bash
# Thin wrapper around "ansible-playbook libvirt-exporter.yml".
set -euo pipefail

usage() {
  cat <<'USAGE'
Usage: ./libvirt-exporter.sh ACTION -i INVENTORY [ansible-playbook options]

  precheck   validate variables, Ceph files, Docker, polkit and the port
  pull       pull the image on every compute
  config     write the configuration, without testing it or touching the container
  deploy     test the new configuration, write it, (re)create the container, verify
  check      verify the running exporter
  stop       stop the container
  destroy    remove the container and its generated configuration

ANSIBLE_VENV=/path/to/venv selects the virtualenv that holds Ansible.

Example:
  ./libvirt-exporter.sh deploy -i inventory.ini -e @vars/site.yml
USAGE
}

action=${1:-}
[ $# -gt 0 ] && shift
case "$action" in
  precheck|pull|config|deploy|check|stop|destroy) ;;
  *) usage; exit 1 ;;
esac

here=$(cd "$(dirname "$0")" && pwd)
[ -z "${ANSIBLE_VENV:-}" ] || export PATH="$ANSIBLE_VENV/bin:$PATH"
command -v ansible-playbook >/dev/null || {
  echo "ansible-playbook not found. Install Ansible or set ANSIBLE_VENV" >&2
  exit 1
}
exec ansible-playbook "$here/libvirt-exporter.yml" -e "libvirt_exporter_action=$action" "$@"
