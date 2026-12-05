$ErrorActionPreference = 'Stop'
$base = 'http://127.0.0.1:18080'
$tenant = '88888888-8888-8888-8888-888888888888'
$run = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds().ToString()
$psql = 'D:\Program Files\PostgreSQL\15\bin\psql.exe'
$results = New-Object System.Collections.Generic.List[object]

function Record($name, $actual, $expected) {
    $ok = "$actual" -eq "$expected"
    $results.Add([pscustomobject]@{ Step = $name; Actual = $actual; Expected = $expected; Pass = $ok }) | Out-Null
}

function Call($method, $path, $token, $body, $extraHeaders) {
    $headers = @{}
    if ($token) { $headers['Authorization'] = "Bearer $token" }
    if ($extraHeaders) { foreach ($k in $extraHeaders.Keys) { $headers[$k] = $extraHeaders[$k] } }
    $params = @{ UseBasicParsing = $true; Method = $method; Uri = "$base$path"; Headers = $headers; TimeoutSec = 20 }
    if ($null -ne $body) {
        $params['Body'] = [Text.Encoding]::UTF8.GetBytes($body)
        $params['ContentType'] = 'application/json'
    }
    try {
        $resp = Invoke-WebRequest @params
        return [pscustomobject]@{ Status = [int]$resp.StatusCode; Body = [string]$resp.Content; Headers = $resp.Headers }
    } catch {
        $r = $_.Exception.Response
        if ($null -eq $r) { throw }
        $stream = $r.GetResponseStream()
        if ($stream.CanSeek) { $stream.Position = 0 }
        $reader = New-Object System.IO.StreamReader($stream)
        $text = $reader.ReadToEnd()
        return [pscustomobject]@{ Status = [int]$r.StatusCode; Body = [string]$text; Headers = $r.Headers }
    }
}

function WaitFor($cond, $timeoutSec, $label) {
    $deadline = (Get-Date).AddSeconds($timeoutSec)
    while ((Get-Date) -lt $deadline) {
        if (& $cond) { return $true }
        Start-Sleep -Milliseconds 500
    }
    return $false
}

# Baseline: mark old outbox events delivered and clear notifications for this tenant.
& $psql -h 127.0.0.1 -p 55440 -U aggrelay -d aggrelay_test -q -c "UPDATE sys_event_outbox SET event_status='delivered' WHERE tenant_id='$tenant' AND event_status <> 'delivered';" | Out-Null
& $psql -h 127.0.0.1 -p 55440 -U aggrelay -d aggrelay_test -q -c "DELETE FROM notifications WHERE tenant_id='$tenant';" | Out-Null

# 1. admin login
$login = Call 'POST' '/api/v1/auth/login' $null ('{"tenant_id":"' + $tenant + '","username":"admin2","password":"E2e-Strong-Pass-2026"}')
Record 'admin login' $login.Status 200
$adminToken = ($login.Body | ConvertFrom-Json).token

# 2. worker was pre-created and bound to admin before API start (enforcer loads at startup)
$workerName = 'e2eworker'
$workerID = (& $psql -h 127.0.0.1 -p 55440 -U aggrelay -d aggrelay_test -tAc "SELECT id FROM users WHERE tenant_id='$tenant' AND username='$workerName' LIMIT 1").Trim()
Record 'worker resolved' ($workerID -ne '') $true
$workerLogin = Call 'POST' '/api/v1/auth/login' $null ('{"tenant_id":"' + $tenant + '","username":"' + $workerName + '","password":"Worker-Strong-Pass-2026"}')
Record 'worker login' $workerLogin.Status 200
$workerToken = ($workerLogin.Body | ConvertFrom-Json).token

# 3. admin creates a task assigned to the worker -> task.created event
$createTask = Call 'POST' '/api/v1/tasks' $adminToken ('{"title":"notify e2e","description":"outbox to notification","assignee_user_id":"' + $workerID + '"}') @{ 'Idempotency-Key' = "task-$run" }
Record 'create task' $createTask.Status 201
$taskID = ($createTask.Body | ConvertFrom-Json).id

# 4. wait for notifications: admin (creator) and worker (assignee) each get task.created
$adminHasCreated = $false
$workerHasCreated = $false
$adminHasCreated = WaitFor {
    $r = Call 'GET' '/api/v1/notifications?limit=50' $adminToken $null $null
    if ($r.Status -ne 200) { return $false }
    $types = @((($r.Body | ConvertFrom-Json).items) | ForEach-Object { $_.type })
    return ($types -contains 'task.created')
} 15 'admin task.created'
Record 'admin notified task.created' $adminHasCreated $true

$workerHasCreated = WaitFor {
    $r = Call 'GET' '/api/v1/notifications?limit=50' $workerToken $null $null
    if ($r.Status -ne 200) { return $false }
    $types = @((($r.Body | ConvertFrom-Json).items) | ForEach-Object { $_.type })
    return ($types -contains 'task.created')
} 15 'worker task.created'
Record 'worker notified task.created' $workerHasCreated $true

$workerList = Call 'GET' '/api/v1/notifications?limit=50' $workerToken $null $null
$workerUnreadBefore = [int](($workerList.Body | ConvertFrom-Json).unread_count)
Record 'worker unread >=1' ($workerUnreadBefore -ge 1) $true
$noteID = @((($workerList.Body | ConvertFrom-Json).items) | Where-Object { $_.type -eq 'task.created' } | Select-Object -First 1).id

# 5. worker marks the notification read (idempotent key) -> 204
$read1 = Call 'POST' "/api/v1/notifications/$noteID/read" $workerToken '{}' @{ 'Idempotency-Key' = "read-$run" }
Record 'mark read first' $read1.Status 204
$read2 = Call 'POST' "/api/v1/notifications/$noteID/read" $workerToken '{}' @{ 'Idempotency-Key' = "read-$run" }
Record 'mark read replay' $read2.Status 204
Record 'mark read replayed header' $read2.Headers['Idempotency-Replayed'] 'true'
$workerList2 = Call 'GET' '/api/v1/notifications?limit=50' $workerToken $null $null
$workerUnreadAfter = [int](($workerList2.Body | ConvertFrom-Json).unread_count)
Record 'unread decreased' ($workerUnreadAfter -eq ($workerUnreadBefore - 1)) $true

# 6. lifecycle notifications: receipt + accepted reach creator (admin)
$receipt = Call 'POST' "/api/v1/tasks/$taskID/receipts" $workerToken '{"content":"done"}' @{ 'Idempotency-Key' = "receipt-$run" }
Record 'submit receipt' $receipt.Status 201
$accept = Call 'POST' "/api/v1/tasks/$taskID/accept" $adminToken '{}' @{ 'Idempotency-Key' = "accept-$run" }
Record 'accept task' $accept.Status 200

$adminGotReceipt = WaitFor {
    $r = Call 'GET' '/api/v1/notifications?limit=50' $adminToken $null $null
    $types = @((($r.Body | ConvertFrom-Json).items) | ForEach-Object { $_.type })
    return ($types -contains 'task.receipt.submitted')
} 15 'admin receipt'
Record 'admin notified receipt' $adminGotReceipt $true
$adminGotAccepted = WaitFor {
    $r = Call 'GET' '/api/v1/notifications?limit=50' $adminToken $null $null
    $types = @((($r.Body | ConvertFrom-Json).items) | ForEach-Object { $_.type })
    return ($types -contains 'task.accepted')
} 15 'admin accepted'
Record 'admin notified accepted' $adminGotAccepted $true

# 7. invalid notification id -> 404 notification_not_found
$bad = Call 'POST' '/api/v1/notifications/not-a-uuid/read' $adminToken '{}' @{ 'Idempotency-Key' = "bad-$run" }
Record 'bad id status' $bad.Status 404
Record 'bad id code' ($bad.Body -match 'notification_not_found') $true

# 8. metrics reflect delivered events
$metrics = (Invoke-WebRequest -UseBasicParsing -Uri "$base/metrics" -TimeoutSec 5).Content
$deliveredLine = ($metrics -split "`n" | Where-Object { $_ -match '^aggrelay_event_delivered_total' } | Select-Object -First 1)
$deliveredVal = 0
if ($deliveredLine) { $deliveredVal = [double]($deliveredLine.Trim() -split '\s+' | Select-Object -Last 1) }
Record 'event_delivered metric > 0' ($deliveredVal -gt 0) $true

$results | Format-Table -AutoSize
$failed = @($results | Where-Object { -not $_.Pass })
if ($failed.Count -gt 0) { Write-Output ("FAILED: " + $failed.Count); exit 1 }
Write-Output 'E2E NOTIFY PASS'
