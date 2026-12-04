# Keycloak Realm Roles

สคริปต์สำหรับสร้างและอัปเดต Realm Roles พร้อม Description โดยเลือก Keycloak และกรอก Realm ที่ต้องการได้

รองรับ Keycloak 3 environment:

- SCTP: `https://auth-sctp.stayx.men`
- FSCP: `https://auth-fscp.stayx.men`
- MCOP: `https://kc-mcop.stayx.men`

## สิ่งที่ต้องมี

- `bash`
- `curl`
- `jq`
- Keycloak admin account ที่มีสิทธิ์จัดการ Realm Roles

ติดตั้ง `jq` บน macOS (หากยังไม่มี):

```bash
brew install jq
```

## วิธีรัน

จาก root ของโปรเจกต์:

```bash
bash './ scripts/add-keycloak-realm-roles.sh'
```

เลือก environment:

```text
Select Keycloak:
  1) SCTP — https://auth-sctp.stayx.men
  2) FSCP — https://auth-fscp.stayx.men
  3) MCOP — https://kc-mcop.stayx.men
Choice [1]:
```

จากนั้นกรอก username, password และ Realm เป้าหมาย:

```text
Keycloak admin username [admin]:
Keycloak admin password:
Target realm [mcop-staff]:
```

Password จะไม่แสดงบนหน้าจอและไม่ถูกบันทึกลงไฟล์

## ผลลัพธ์

- `created` — สร้าง role ใหม่พร้อม Description
- `updated` — อัปเดต Description ของ role ที่มีอยู่แล้ว

ตัวอย่าง:

```text
created: web-manage.deposit.admin — ระบบเงินฝาก (Deposit) - Admin
updated: web-manage.deposit.user — ระบบเงินฝาก (Deposit) - User
```

## รันแบบไม่แสดงเมนู

สามารถส่งค่าผ่าน environment variables ได้:

```bash
read -rsp 'Keycloak admin password: ' KEYCLOAK_ADMIN_PASSWORD
echo
export KEYCLOAK_ADMIN_PASSWORD

KEYCLOAK_URL=https://auth-sctp.stayx.men \
KEYCLOAK_REALM=mcop-staff \
KEYCLOAK_ADMIN=admin \
bash './ scripts/add-keycloak-realm-roles.sh'

unset KEYCLOAK_ADMIN_PASSWORD
```

ห้ามบันทึก password จริงลงในสคริปต์หรือ commit เข้า Git
