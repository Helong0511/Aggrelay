# -*- coding: utf-8 -*-
import paramiko
c = paramiko.SSHClient(); c.set_missing_host_key_policy(paramiko.AutoAddPolicy())
c.connect('43.159.228.15', 22, 'ubuntu', '`Z84K.75QseHW{c', timeout=30)
for cmd in ['ls -la /tmp/aggrelay-web/ | head -20', 'ls -la /tmp/aggrelay-web/public/ 2>/dev/null || echo NO_PUBLIC', 'ls /var/www/aggrelay/ | head -10', 'ls /var/www/aggrelay/favicon.svg 2>/dev/null || echo NO_FAVICON']:
    _, so, _ = c.exec_command(cmd)
    print('$', cmd); print(so.read().decode())
c.close()
