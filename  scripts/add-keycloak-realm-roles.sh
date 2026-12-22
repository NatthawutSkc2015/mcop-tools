#!/usr/bin/env bash
set -euo pipefail

if [[ -z "${KEYCLOAK_URL:-}" ]]; then
  printf 'Select Keycloak:\n  1) SCTP — https://auth-sctp.stayx.men\n  2) FSCP — https://auth-fscp.stayx.men\n  3) MCOP — https://kc-mcop.stayx.men\n'
  read -rp 'Choice [1]: ' choice
  case "${choice:-1}" in
    1) KEYCLOAK_URL=https://auth-sctp.stayx.men ;;
    2) KEYCLOAK_URL=https://auth-fscp.stayx.men ;;
    3) KEYCLOAK_URL=https://kc-mcop.stayx.men ;;
    *) echo 'Invalid choice' >&2; exit 2 ;;
  esac
fi

if [[ -z "${KEYCLOAK_ADMIN:-}" ]]; then
  read -rp 'Keycloak admin username [admin]: ' KEYCLOAK_ADMIN
  KEYCLOAK_ADMIN=${KEYCLOAK_ADMIN:-admin}
fi
if [[ -z "${KEYCLOAK_ADMIN_PASSWORD:-}" ]]; then
  read -rsp 'Keycloak admin password: ' KEYCLOAK_ADMIN_PASSWORD
  echo
fi
if [[ -z "${KEYCLOAK_REALM:-}" ]]; then
  read -rp 'Target realm [mcop-staff]: ' KEYCLOAK_REALM
  KEYCLOAK_REALM=${KEYCLOAK_REALM:-mcop-staff}
fi

if (( $# == 0 )); then
  set -- \
    web-manage.deposit.admin \
    web-manage.deposit.user \
    web-lending.lending.admin \
    web-lending.lending.user \
    web-lending.debt-collection.admin \
    web-lending.debt-collection.user \
    web-manage.share-capital.admin \
    web-manage.share-capital.user \
    app-pos.finance.admin \
    app-pos.finance.user \
    web-manage.finance.admin \
    web-manage.finance.user \
    web-manage.finance-it.admin \
    web-manage.membership.admin \
    web-manage.membership.user \
    web-member.membership.admin \
    web-member.membership.user \
    web-hrm.welfare-employee.admin \
    web-hrm.welfare-employee.user \
    web-hrm.personnel.admin \
    web-hrm.personnel.user \
    web-manage.welfare-member.admin \
    web-manage.welfare-member.user \
    web-accounting.accounting.admin \
    web-accounting.accounting.user \
    web-manage.petition.admin \
    web-manage.petition.user \
    web-meeting.meeting-minutes.admin \
    web-meeting.meeting-minutes.user \
    web-manage.e-saraban.admin \
    web-manage.e-saraban.user \
    web-stock.inventory-asset.admin \
    web-stock.inventory-asset.user \
    web-manage.atm.admin \
    web-manage.atm.user \
    web-queue.queue.admin \
    web-queue.queue.user \
    web-event.activity-registration.admin \
    web-event.activity-registration.user \
    web-investment.investment.admin \
    web-investment.investment.user \
    web-event.lucky-draw.admin \
    web-event.lucky-draw.user \
    web-manage.member-info.admin \
    web-manage.member-info.user \
    web-mis.mis.admin \
    web-mis.mis.user
fi

KEYCLOAK_ADMIN_REALM=${KEYCLOAK_ADMIN_REALM:-master}

for command in curl jq; do
  command -v "$command" >/dev/null 2>&1 || {
    echo "Cannot find $command" >&2
    exit 127
  }
done

case "$KEYCLOAK_URL" in
  http://*|https://*) ;;
  *) KEYCLOAK_URL="https://$KEYCLOAK_URL" ;;
esac
KEYCLOAK_URL=${KEYCLOAK_URL%/}
admin_realm=$(jq -rn --arg value "$KEYCLOAK_ADMIN_REALM" '$value | @uri')
realm=$(jq -rn --arg value "$KEYCLOAK_REALM" '$value | @uri')
if ! response=$(printf '%s' "$KEYCLOAK_ADMIN_PASSWORD" | curl -fsS \
  --data-urlencode 'password@-' \
  --data-urlencode "username=$KEYCLOAK_ADMIN" \
  --data-urlencode 'client_id=admin-cli' \
  --data-urlencode 'grant_type=password' \
  "$KEYCLOAK_URL/realms/$admin_realm/protocol/openid-connect/token"); then
  echo "Keycloak authentication failed" >&2
  exit 1
fi

token=$(jq -er '.access_token' <<<"$response") || {
  echo "Keycloak response did not contain an access token" >&2
  exit 1
}

description_for() {
  case "${1%.*}" in
    web-manage.deposit) system='ระบบเงินฝาก (Deposit)' ;;
    web-lending.lending) system='ระบบสินเชื่อ (Lending)' ;;
    web-lending.debt-collection) system='ระบบติดตามหนี้ (Debt Collection)' ;;
    web-manage.share-capital) system='ระบบทุนเรือนหุ้น (Share Capital)' ;;
    app-pos.finance) system='ระบบการเงิน POS (Finance POS)' ;;
    web-manage.finance) system='ระบบการเงิน Manage (Finance Manage)' ;;
    web-manage.finance-it) system='ระบบการเงิน Manage (Finance IT Manage)' ;;
    web-manage.membership|web-member.membership) system='ระบบสมาชิก (Membership)' ;;
    web-hrm.welfare-employee) system='ระบบสวัสดิการบุคลากร (Employee Welfare)' ;;
    web-hrm.personnel) system='ระบบบุคลากร (Personnel)' ;;
    web-manage.welfare-member) system='ระบบสวัสดิการสมาชิก (Member Welfare)' ;;
    web-accounting.accounting) system='ระบบบัญชี (Accounting)' ;;
    web-manage.petition) system='ระบบคำร้อง (Petition)' ;;
    web-meeting.meeting-minutes) system='ระบบวาระที่ประชุม (Meeting)' ;;
    web-manage.e-saraban) system='ระบบ e-Saraban (e-Saraban)' ;;
    web-stock.inventory-asset) system='ระบบพัสดุและครุภัณฑ์ (Inventory and Asset)' ;;
    web-manage.atm) system='ระบบ ATM Online (ATM Online)' ;;
    web-queue.queue) system='ระบบคิว (Queue)' ;;
    web-event.activity-registration) system='ระบบลงทะเบียนกิจกรรม (Activity Registration)' ;;
    web-investment.investment) system='ระบบการลงทุน (Investment)' ;;
    web-event.lucky-draw) system='ระบบสุ่มรางวัล (Lucky Draw)' ;;
    web-manage.member-info) system='ระบบข้อมูลสมาชิก (Member Information)' ;;
    web-mis.mis) system='ระบบสารสนเทศเพื่อการบริหาร (MIS)' ;;
    *) system="$1" ;;
  esac

  case "${1##*.}" in
    admin) access='Admin' ;;
    user) access='User' ;;
    *) access='Role' ;;
  esac
  printf '%s - %s' "$system" "$access"
}

for role in "$@"; do
  if [[ -z "$role" ]]; then
    echo "Role name must not be empty" >&2
    exit 2
  fi

  encoded_role=$(jq -rn --arg value "$role" '$value | @uri')
  role_url="$KEYCLOAK_URL/admin/realms/$realm/roles/$encoded_role"
  status=$(curl -sS -o /dev/null -w '%{http_code}' \
    -H "Authorization: Bearer $token" \
    "$role_url")
  description=$(description_for "$role")
  payload=$(jq -nc --arg name "$role" --arg description "$description" \
    '{name: $name, description: $description}')

  case "$status" in
    200)
      curl -fsS -o /dev/null -X PUT \
        -H "Authorization: Bearer $token" \
        -H 'Content-Type: application/json' \
        --data "$payload" \
        "$role_url"
      printf 'updated: %s — %s\n' "$role" "$description"
      ;;
    404)
      curl -fsS -o /dev/null \
        -H "Authorization: Bearer $token" \
        -H 'Content-Type: application/json' \
        --data "$payload" \
        "$KEYCLOAK_URL/admin/realms/$realm/roles"
      printf 'created: %s — %s\n' "$role" "$description"
      ;;
    *)
      echo "Failed to check role $role: HTTP $status" >&2
      exit 1
      ;;
  esac
done
