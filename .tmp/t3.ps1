$ErrorActionPreference = 'Stop'
$base = 'http://127.0.0.1:18080'
$tenant = '99999999-9999-9999-9999-999999999999'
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
Write-Output ("TYPE=" + $login.GetType().FullName)
Write-Output ("STATUS=" + $login.Status + " BODY=" + $login.Body)
