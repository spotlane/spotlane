# Windows boot time on AWS

Status: the change below is implemented but not measured. The boot has never been split into
phases on a live VM, so every phase time here is an expectation, marked as such. Do not release it
before the [live measurement](#live-measurement) passes.

## Problem

Measured on 2026-12-16 with `windows25-full-x64`, from job queued to agent bootstrap:

| Instance | Time |
|---|---|
| t3a.large | 7m13s |
| m7i.xlarge | 6m00s |

The time passes before the agent contacts the control plane. Twice the vCPUs of a newer generation
saved only 17%, so CPU is not the main factor.

## What happens in that time

| Phase | Runs on a sysprepped image | Runs without sysprep | Log |
|---|---|---|---|
| Control plane places the job, EC2 starts the VM | yes | yes | `pendingTime` in the instance identity document |
| Windows loads, reading blocks from the snapshot in S3 | yes | yes | System log, Kernel-General event 12 |
| Sysprep specialize: devices, new SID and computer name | yes | no | `C:\Windows\Panther\setupact.log` |
| Out of Box Experience (OOBE) | yes | no | `C:\Windows\Panther\UnattendGC\setupact.log` |
| Restarts between those phases | yes | no | Kernel-General events 12 and 13 |
| Component servicing left over from the image build | yes, until this change | no | `C:\Windows\Logs\CBS\CBS.log` |
| EC2Launch `boot`, `network`, `preReady` | yes | yes | `C:\ProgramData\Amazon\EC2Launch\log\agent.log` |
| User data up to the agent start | yes | yes | creation time of `C:\ProgramData\spotlane\started` |

EC2Launch runs its stages one after the other, and user data runs after `preReady`
([EC2Launch v2](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2launch-v2.html)). The image
already keeps only three tasks: extend the volume, activate Windows and set the Administrator
password. There is little left to trim there.

Volumes created from a snapshot download their blocks from S3, with higher latency until that is
done ([EBS initialization](https://docs.aws.amazon.com/ebs/latest/userguide/initalize-volume.html)).
This slows every phase, so fewer phases also means fewer slow reads.

## Options

Costs are us-east-1. "Expected" times are estimates, not measurements.

| Option | Expected queue to bootstrap | Extra cost | Extra setup |
|---|---|---|---|
| Today | 6m00s to 7m13s, measured | none | none |
| **No sysprep** (chosen) | 2 to 3 min | none; about $0.02 less VM time per job on an m7i.xlarge | none |
| EC2 Fast Launch | 2m06s to 2m32s at best | $0.02 to $0.05 of snapshot storage per launch, plus one temporary t3 boot per launch | service-linked role, `EC2FastLaunchFullAccess` or a launch template |
| EBS volume initialization at 300 MiB/s | unknown; a 30 GiB snapshot still takes about 100 s to load | about $0.11 per launch for 30 GiB | none |
| EBS fast snapshot restore | unknown | $540 per month per snapshot and zone | enable on each new image |
| Hot warm pool | no boot wait | the VM rate for every idle hour | a pool in the config |

How the numbers were made:

- **Fast Launch time:** AWS says "up to 65% faster"
  ([API reference](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_EnableFastLaunch.html))
  without a baseline. 35% of the measured times is 2m06s and 2m32s.
- **No sysprep time:** Fast Launch runs specialize and OOBE on a temporary VM and keeps a snapshot
  of the result
  ([how it works](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/win-ami-config-fast-launch.html)).
  An image taken without sysprep is already in that state, so a similar time is expected.
- **Fast Launch cost:** the AWS example is $0.02 to $0.05 per snapshot and about $5 per month for a
  target of five ([costs](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/win-fast-launch-manage-costs.html)).
  Every launch uses up a snapshot, and EC2 boots a t3 VM to replace it.
- **Initialization rate:** 100 to 300 MiB/s, billed on the full snapshot data size. The
  [pricing page](https://aws.amazon.com/ebs/pricing/) uses $0.0036 per GB at 300 MiB/s in an example
  that names no region. The quota is 5,000 MiB/s of concurrent requests per region, which is 16
  launches at that rate. The 30 GiB is an assumption.
- **Fast snapshot restore:** $0.75 per hour for each snapshot in each zone, for 720 hours.
- **VM time saved:** four minutes at about $0.39 per hour. That rate is the $0.2016 Linux price plus
  an assumed licence fee of $0.046 per vCPU-hour; check it in the Price List.

## Decision

The AWS image is no longer generalized. `99-generalize.ps1` runs `EC2Launch.exe reset --clean`
instead of sysprep, so EC2Launch treats the next boot as the first one. It costs nothing, needs no
IAM, has no snapshot stock that can run out in a burst, and shortens the boot that a warm pool
refill waits for too.

Fast Launch is the fallback if the measurement fails. It prepares the same state for money, falls
back to the slow boot when its snapshots run out, and allows 40 parallel preparations per region.
Its documentation does not say whether Spot launches use the snapshots, and most jobs run on Spot.

Three smaller changes come with it:

- Component cleanup moved to `80-servicing.ps1`, before the last restart of the build. It ran after
  it, so any servicing it left pending was finished by every VM on its first boot. This applies to
  all three clouds.
- EC2Launch sets a random Administrator password on first boot. Without sysprep, all VMs would
  otherwise keep the password of the build VM.
- On AWS the user data no longer looks up the supported partition size, because EC2Launch has
  already extended the volume.

### What this gives up

- All VMs of one image share a machine SID and a computer name. Since the updates of August 2025,
  Windows Server 2025 refuses Kerberos and NTLM authentication between machines with the same SID
  ([Microsoft KB5070568](https://support.microsoft.com/help/5070568)). One runner VM therefore
  cannot open a file share, RDP or WinRM session on another runner VM of the same image.
- Microsoft requires sysprep for duplicated installations, so ask Microsoft support only about
  problems that also occur on a sysprepped image.
- Software that identifies a machine by its SID, `MachineGuid` or name sees one machine.

A normal job runs alone on its VM, joins no domain and accepts no inbound connection, so none of
this affects it. For jobs that need unique machines, build with:

```bash
PKR_VAR_aws_windows_generalize=true make -C images build IMAGE=windows25-full-x64 CLOUD=aws
```

In an installed stack, set the same environment variable on the image build project. The template
has no parameter for it, so a stack update can remove it.

## Live measurement

Creates billed AWS resources: get approval first. Expected cost is below $5: two image builds of
about an hour on an m7i.xlarge, 20 launches of about 10 minutes, and two snapshots for a day.

1. **Build two images** from the same commit, one with `aws_windows_generalize=true`. Note both AMI
   IDs. The sysprepped image is the baseline. It includes the servicing fix, so it may already beat
   the numbers above.
2. **Launch without a control plane.** For each image, launch five m7i.xlarge and five t3a.large
   with a 128 GiB gp3 root volume, IMDSv2 required, shutdown behavior `terminate`, spread over two
   zones. Use [`images/tools/boot-report.ps1`](../images/tools/boot-report.ps1) as user data, with
   its output sent to the serial console:

   ```powershell
   <powershell>
   $report = & { <contents of boot-report.ps1> } *>&1 | Out-String -Width 200
   $port = New-Object System.IO.Ports.SerialPort 'COM1', 115200
   $port.Open(); $port.Write($report); $port.Close()
   </powershell>
   ```

   Read it with `aws ec2 get-console-output --latest --output text --instance-id ...`. The script
   prints each phase in seconds since launch and how much the disk read.
3. **Split the time.** Fill in the median of each phase, per image and type. Compare the disk read
   time with the length of the boot to see how much lazy loading costs.
4. **Try the initialization rate once.** Launch three more m7i.xlarge from the faster image with
   `VolumeInitializationRate=300`. Adopt it only if it saves more than its price.
5. **Run real jobs.** In a test stack, run five jobs per type on the faster image with
   `boot-report.ps1` as a step, and measure job queued to agent bootstrap as before.
6. **Clean up:** terminate the VMs, deregister both images, delete their snapshots and the stack.

Accept the change when all of these hold:

- the median from job queued to bootstrap is below 3 minutes on m7i.xlarge;
- user data ran exactly once on every launch, also in a zone and subnet other than the build's;
- the image built on an m7i boots on AMD (t3a);
- `cscript C:\Windows\System32\slmgr.vbs /xpr` reports an activated Windows;
- `docker run` works, and the volume has its full 128 GiB.

If user data does not run or activation fails, set `aws_windows_generalize` back to `true` and
evaluate Fast Launch. Afterwards, replace the expectations in this file with the measured numbers
and set the control plane's `windowsBootLatency` for AWS to the measured median.
