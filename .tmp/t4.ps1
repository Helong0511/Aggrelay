$ErrorActionPreference = 'Stop'
$base = 'http://127.0.0.1:18080'
$tenant = '99999999-9999-9999-9999-999999999999'
$secret = '0123456789abcdef0123456789abcdef'
$results = New-Object System.Collections.Generic.List[object]

function Record($name, $actual, $expected) {
    $ok = "$actual" -eq "$expected"
    $results.Add([pscustomobject]@{ Step = $name; Actual = $actual; Expected = $expected; Pass = $ok })
}

function Call($method, $path, $token, $body, $extraHeaders) {
    $headers = @{}
    if ($token) { $headers['Authorization'] = "Bearer $token" }
    if ($extraHeaders) { foreach ($k in $extraHeaders.Keys) { $headers[$k] = $extraHeaders[$k] } }
    $params = @{
        UseBasicParsing = $true
        Method = $method
        Uri = "$base$path"
        Headers = $headers
        TimeoutSec = 15
    }
    if ($null -ne $body) {
        $bytes = [Text.Encoding]::UTF8.GetBytes($body)
        $params['Body'] = $bytes
        $params['ContentType'] = 'application/json'
    }
    try {
        $resp = Invoke-WebRequest @params
        return [pscustomobject]@{ Status = [int]$resp.StatusCode; Body = [string]$resp.Content; Headers = $resp.Headers }
    } catch {
        $r = $_.Exception.Response
        if ($null -eq $r) { throw }
        $reader = New-Object System.IO.StreamReader($r.GetResponseStream())
        $text = $reader.ReadToEnd()
        return [pscustomobject]@{ Status = [int]$r.StatusCode; Body = [string]$text; Headers = $r.Headers }
    }
}

$login = Call 'POST' '/api/v1/auth/login' $null ('{"tenant_id":"' + $tenant + '","username":"admin","password":"E2e-Strong-Pass-2026"}')
Write-Output ("DEBUG login status=" + $login.Status + " body=" + $login.Body)
Record 'admin login' $login.Status 200
$adminToken = ($login.Body | ConvertFrom-Json).token

$workerName = 'worker-e2e'
$createUser = Call 'POST' '/api/v1/users' $adminToken ('{"username":"' + $workerName + '","password":"Worker-Strong-Pass-2026"}') @{ 'Idempotency-Key' = 'e2e-user-1' }
Record 'create worker' $createUser.Status 201
$workerID = ($createUser.Body | ConvertFrom-Json).user_id

$workerLogin = Call 'POST' '/api/v1/auth/login' $null ('{"tenant_id":"' + $tenant + '","username":"' + $workerName + '","password":"Worker-Strong-Pass-2026"}')
Record 'worker login' $workerLogin.Status 200
$workerToken = ($workerLogin.Body | ConvertFrom-Json).token

$taskBody = '{"title":"E2E task","description":"outbox check","assignee_user_id":"' + $workerID + '"}'
$createTask = Call 'POST' '/api/v1/tasks' $adminToken $taskBody @{ 'Idempotency-Key' = 'e2e-task-1' }
Record 'create task' $createTask.Status 201
$taskID = ($createTask.Body | ConvertFrom-Json).id

$replay = Call 'POST' '/api/v1/tasks' $adminToken $taskBody @{ 'Idempotency-Key' = 'e2e-task-1' }
Record 'task replay status' $replay.Status 201
Record 'task replay header' $replay.Headers['Idempotency-Replayed'] 'true'

$receipt = Call 'POST' "/api/v1/tasks/$taskID/receipts" $workerToken '{"content":"done"}' @{ 'Idempotency-Key' = 'e2e-receipt-1' }
Record 'submit receipt' $receipt.Status 200
$accept = Call 'POST' "/api/v1/tasks/$taskID/accept" $adminToken '{}' @{ 'Idempotency-Key' = 'e2e-accept-1' }
Record 'accept task' $accept.Status 200

$events = Call 'GET' '/api/v1/events?limit=50' $adminToken $null $null
Record 'list events' $events.Status 200
$list = ($events.Body | ConvertFrom-Json).items
$types = @($list | ForEach-Object { $_.event_type })
Record 'has task.created' ([bool]($types -contains 'task.created')) 'True'
Record 'has task.receipt.submitted' ([bool]($types -contains 'task.receipt.submitted')) 'True'
Record 'has task.accepted' ([bool]($types -contains 'task.accepted')) 'True'

$whBody = '{"hello":"world"}'
$ts = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds().ToString()
$hmac = [System.Security.Cryptography.HMACSHA256]::new([Text.Encoding]::UTF8.GetBytes($secret))
$hash = $hmac.ComputeHash([Text.Encoding]::UTF8.GetBytes("$ts.$whBody"))
$sig = 'sha256=' + (($hash | ForEach-Object { $_.ToString('x2') }) -join '')
$whHeaders = @{
    'X-Webhook-Event-Id' = 'ext-evt-1'
    'X-Webhook-Event-Type' = 'external.ping'
    'X-Webhook-Event-Version' = '1'
    'X-Webhook-Timestamp' = $ts
    'X-Webhook-Nonce' = 'nonce-1'
    'X-Webhook-Signature' = $sig
}
$wh = Call 'POST' "/api/v1/webhooks/$tenant/demo" $null $whBody $whHeaders
Record 'webhook first' $wh.Status 202
$whDup = Call 'POST' "/api/v1/webhooks/$tenant/demo" $null $whBody $whHeaders
Record 'webhook duplicate' $whDup.Status 200

$badHeaders = @{}; foreach ($k in $whHeaders.Keys) { $badHeaders[$k] = $whHeaders[$k] }; $badHeaders['X-Webhook-Signature'] = 'sha256=deadbeef'
$whBad = Call 'POST' "/api/v1/webhooks/$tenant/demo" $null $whBody $badHeaders
Record 'webhook bad signature' $whBad.Status 401

$verHeaders = @{}; foreach ($k in $whHeaders.Keys) { $verHeaders[$k] = $whHeaders[$k] }; $verHeaders['X-Webhook-Event-Version'] = '2'
$whVer = Call 'POST' "/api/v1/webhooks/$tenant/demo" $null $whBody $verHeaders
Record 'webhook bad version' $whVer.Status 400

$events2 = Call 'GET' '/api/v1/events?limit=50' $adminToken $null $null
$types2 = @((($events2.Body | ConvertFrom-Json).items) | ForEach-Object { $_.event_type })
Record 'has webhook event' ([bool]($types2 -contains 'external.ping')) 'True'

$pending = @(($events2.Body | ConvertFrom-Json).items | Where-Object { $_.status -eq 'pending' })
Record 'pending events exist' ([bool]($pending.Count -gt 0)) 'True'
$pendingID = $pending[0].id
$retryPending = Call 'POST' "/api/v1/events/$pendingID/retry" $adminToken '{}' @{ 'Idempotency-Key' = 'e2e-retry-pending' }
Record 'retry pending' $retryPending.Status 409

& "D:\Program Files\PostgreSQL\15\bin\psql.exe" -h 127.0.0.1 -p 55440 -U aggrelay -d aggrelay_test -q -c "UPDATE sys_event_outbox SET event_status='failed', attempts=1, last_error='e2e' WHERE id='$pendingID';" | Out-Null
$retryOK = Call 'POST' "/api/v1/events/$pendingID/retry" $adminToken '{}' @{ 'Idempotency-Key' = 'e2e-retry-ok' }
Record 'retry failed event' $retryOK.Status 200
$after = Call 'GET' '/api/v1/events?limit=100' $adminToken $null $null
$item = @((($after.Body | ConvertFrom-Json).items) | Where-Object { $_.id -eq $pendingID })[0]
Record 'retried status' $item.status 'pending'

$results | Format-Table -AutoSize
$failed = @($results | Where-Object { -not $_.Pass })
if ($failed.Count -gt 0) { Write-Output ("FAILED: " + $failed.Count); exit 1 }
Write-Output 'E2E PASS'
