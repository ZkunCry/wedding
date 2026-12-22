$ErrorActionPreference = 'Stop'
$server = 'aeo2@87.242.117.21'
$stage = 'wedding-setup-' + [guid]::NewGuid().ToString('N')
$files = 'backup.py', 'wedding-backup.service', 'wedding-backup.timer'
$paths = $files | ForEach-Object { Join-Path $PSScriptRoot $_ }
$hostsFile = Join-Path $PSScriptRoot '../.data/deploy_hosts'
$options = @('-o', "UserKnownHostsFile=$hostsFile", '-o', 'StrictHostKeyChecking=yes')
ssh @options $server "mkdir -m 700 $stage"
if ($LASTEXITCODE) { throw 'SSH connection or staging failed' }
scp @options @paths "${server}:$stage/"
if ($LASTEXITCODE) { throw 'Upload failed' }
$command = @(
    "cd $stage"
    'sudo install -D -m 0644 backup.py /usr/local/lib/wedding/backup.py'
    'sudo install -m 0644 wedding-backup.service wedding-backup.timer /etc/systemd/system/'
    'sudo systemctl daemon-reload'
    'sudo systemctl start wedding-backup.service'
    'sudo systemctl enable --now wedding-backup.timer'
    'sudo journalctl -u wedding-backup.service -n 5 --no-pager'
    'systemctl is-enabled wedding-backup.timer'
    'systemctl is-active wedding-backup.timer'
    'systemctl list-timers wedding-backup.timer --no-pager'
    'rm backup.py wedding-backup.service wedding-backup.timer'
    "cd .. && rmdir $stage"
) -join ' && '
ssh @options -t $server $command
if ($LASTEXITCODE) { throw 'Check sudo journalctl -u wedding-backup.service -n 10' }
