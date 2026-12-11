# The Agent owns this stdio connection. Only an in-flight request opens YouRun.
# Latin-1 maps bytes one-to-one so Content-Length and UTF-8 survive ReadBlock.
$ErrorActionPreference = 'Stop'
$bytes = [Text.Encoding]::GetEncoding(28591)
$reader = [IO.StreamReader]::new([Console]::OpenStandardInput(), $bytes, $false)
$outputStream = [Console]::OpenStandardOutput()
while ($null -ne ($line = $reader.ReadLine())) {
    if ([string]::IsNullOrWhiteSpace($line)) { continue }
    $header = $line.StartsWith('Content-Length:', [StringComparison]::OrdinalIgnoreCase)
    if ($header) {
        $length = [int]$line.Substring(15).Trim()
        if ($length -lt 0 -or $length -gt 16777216) { throw 'Invalid MCP frame size' }
        do {
            $line = $reader.ReadLine()
            if ($null -eq $line) { throw 'Incomplete MCP header' }
        } while ($line.Length -gt 0)
        $chars = [char[]]::new($length)
        if ($reader.ReadBlock($chars, 0, $length) -ne $length) { throw 'Incomplete MCP request' }
        $payload = $bytes.GetBytes($chars)
    } else {
        $payload = $bytes.GetBytes($line)
    }
    $start = [Diagnostics.ProcessStartInfo]::new($executable, 'mcp')
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.RedirectStandardInput = $true
    $start.RedirectStandardOutput = $true
    $worker = [Diagnostics.Process]::new()
    $worker.StartInfo = $start
    $response = [IO.MemoryStream]::new()
    try {
        [void]$worker.Start()
        $copy = $worker.StandardOutput.BaseStream.CopyToAsync($response)
        $inputStream = $worker.StandardInput.BaseStream
        try {
            if ($header) {
                $prefix = $bytes.GetBytes(('Content-Length: {0}{1}{1}' -f $payload.Length, [Environment]::NewLine))
                $inputStream.Write($prefix, 0, $prefix.Length)
            }
            $inputStream.Write($payload, 0, $payload.Length)
            if (!$header) { $inputStream.WriteByte(10) }
        } finally {
            $inputStream.Close()
        }
        $worker.WaitForExit()
        $copy.GetAwaiter().GetResult() | Out-Null
        if ($worker.ExitCode -ne 0) { throw 'YouRun unavailable' }
        $response.Position = 0
        $response.CopyTo($outputStream)
        $outputStream.Flush()
        continue
    } catch {
        # An upgrade can temporarily make the alias unavailable. Keep the
        # client's transport alive, and never replay a tool call automatically.
        $request = [Text.Encoding]::UTF8.GetString($payload) | ConvertFrom-Json
        if ($null -eq $request.id) { continue }
        $failure = @{ jsonrpc = '2.0'; id = $request.id
            error = @{ code = -32000; message = 'YouRun unavailable. Retry after the Store update.' } }
        $reply = [Text.Encoding]::UTF8.GetBytes(($failure | ConvertTo-Json -Compress))
    } finally {
        $response.Dispose()
        $worker.Dispose()
    }
    if ($header) {
        $prefix = $bytes.GetBytes(('Content-Length: {0}{1}{1}' -f $reply.Length, [Environment]::NewLine))
        $outputStream.Write($prefix, 0, $prefix.Length)
    }
    $outputStream.Write($reply, 0, $reply.Length)
    if (!$header) { $outputStream.WriteByte(10) }
    $outputStream.Flush()
}
