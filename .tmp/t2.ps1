$ErrorActionPreference = 'Stop'
$results = New-Object System.Collections.Generic.List[object]
function Record($name, $actual, $expected) {
    $ok = "$actual" -eq "$expected"
    $results.Add([pscustomobject]@{ Step = $name; Actual = $actual; Expected = $expected; Pass = $ok })
}
function Call($method, $path, $token, $body, $extraHeaders) {
    $headers = @{}
    if ($token) { $headers['Authorization'] = "Bearer $token" }
    $params = @{ UseBasicParsing = $true; Method = $method; Uri = "http://127.0.0.1:18080$path"; Headers = $headers; TimeoutSec = 15 }
    if ($null -ne $body) { $params['Body'] = [Text.Encoding]::UTF8.GetBytes($body); $params['ContentType'] = 'application/json' }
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
$b = '{"tenant_id":"99999999-9999-9999-9999-999999999999","username":"admin","password":"E2e-Strong-Pass-2026"}'
$login = Call 'POST' '/api/v1/auth/login' $null $b
Write-Output ("TYPE=" + $login.GetType().FullName)
Write-Output ("STATUS=" + $login.Status)
Record 'x' $login.Status 200
Write-Output ("BODY=" + $login.Body)
