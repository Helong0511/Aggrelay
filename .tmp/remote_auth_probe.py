import paramiko, sys

HOST = "43.159.228.15"; USER = "ubuntu"

variants = [
    "Z84K.75QseHW{c",
    "`Z84K.75QseHW{c",
    "Z84K.75QseHW{c`",
]

t = paramiko.Transport((HOST, 22))
t.connect()
try:
    t.auth_none(USER)
except paramiko.BadAuthenticationType as e:
    print("allowed auth types:", e.allowed_types)

for pwd in variants:
    t2 = paramiko.Transport((HOST, 22))
    t2.connect()
    try:
        t2.auth_password(USER, pwd)
        print(f"SUCCESS with password repr={pwd!r}")
        t2.close()
        break
    except paramiko.AuthenticationException:
        print(f"fail: {pwd!r}")
        t2.close()
    except Exception as e:
        print(f"error {pwd!r}: {type(e).__name__}: {e}")
        t2.close()

t.close()
