# Windows boot time on AWS

Status: implemented and measured. Ten real jobs started a median of 1m44s (m7i.xlarge) and 1m42s
(t3a.large) after they were queued. The VM boot from launch to user data takes 88 s instead of 235 s
on an m7i.xlarge.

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

### Measured split

Measured on 2026-12-16 in ap-northeast-2 with on-demand VMs in two zones, a 128 GiB gp3 root volume
and no control plane. "Released" is the v0.4.1 image, "new" is the image without sysprep. Values are
medians of three boots per column, in seconds since `pendingTime`.

| End of phase | m7i.xlarge released | m7i.xlarge new | t3a.large released | t3a.large new |
|---|---|---|---|---|
| Windows kernel starts | 29 | 31 | 22 | 23 |
| Specialize done, Windows shuts down | 117 | - | 132 | - |
| Windows kernel starts again | 124 | - | 137 | - |
| EC2Launch `boot` stage done | 219 | 66 | 235 | 62 |
| Windows is ready | 223 | 69 | 248 | 66 |
| User data runs | 235 | 88 | 262 | 86 |

Twenty more boots, five per column, timed only from the launch call to "Windows is Ready" in the
console output, gave medians of 232, 67, 253 and 65 s and worst cases of 243, 71, 265 and 66 s.

The last boot of the released image read about 1,430 MiB from the volume, the new image about 600 MiB.
The released image reaches user data in about four minutes, but its jobs took six to seven. The
missing two to three minutes did not appear in the [real jobs](#real-jobs) on the new image. Their
cause is unknown: the earlier jobs ran in another region with another image build.

### Real jobs

Measured on 2026-12-16 in ap-northeast-2 with the new image, a v0.4.1-based control plane on Lambda
and Spot VMs. Five jobs per type, medians with the range in brackets.

| From job queued to | m7i.xlarge | t3a.large |
|---|---|---|
| Agent process started | 1m31s (1m22s to 2m21s) | 1m22s (1m16s to 1m29s) |
| Job started on GitHub | 1m44s (1m36s to 2m36s) | 1m42s (1m37s to 1m48s) |

From VM launch to agent start the medians are 90 s and 81 s. The slowest job was the first one; its
VM booted more slowly than the others. The released image did not run real jobs in this setup, so
compare these numbers with the 6m00s and 7m13s above with care.

## Options

Costs are us-east-1. "Expected" times are estimates unless marked as measured.

| Option | Expected queue to bootstrap | Extra cost | Extra setup |
|---|---|---|---|
| Today | 6m00s to 7m13s, measured | none | none |
| **No sysprep** (chosen) | 1m31s on m7i.xlarge, 1m22s on t3a.large, measured | none; about $0.02 less VM time per job on an m7i.xlarge | none |
| EC2 Fast Launch | 2m06s to 2m32s at best | $0.02 to $0.05 of snapshot storage per launch, plus one temporary t3 boot per launch | service-linked role, `EC2FastLaunchFullAccess` or a launch template |
| EBS volume initialization at 300 MiB/s | unknown; a 30 GiB snapshot still takes about 100 s to load | about $0.11 per launch for 30 GiB | none |
| EBS fast snapshot restore | unknown | $540 per month per snapshot and zone | enable on each new image |
| Hot warm pool | no boot wait | the VM rate for every idle hour | a pool in the config |

How the numbers were made:

- **Fast Launch time:** AWS says "up to 65% faster"
  ([API reference](https://docs.aws.amazon.com/AWSEC2/latest/APIReference/API_EnableFastLaunch.html))
  without a baseline. 35% of the measured times is 2m06s and 2m32s.
- **No sysprep time:** the difference between the two images in the [measured split](#measured-split),
  147 s on m7i.xlarge and 176 s on t3a.large. Fast Launch runs specialize and OOBE on a temporary VM
  and keeps a snapshot of the result
  ([how it works](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/win-ami-config-fast-launch.html)),
  so it pays for the state this image is already in.
- **Fast Launch cost:** the AWS example is $0.02 to $0.05 per snapshot and about $5 per month for a
  target of five ([costs](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/win-fast-launch-manage-costs.html)).
  Every launch uses up a snapshot, and EC2 boots a t3 VM to replace it.
- **Initialization rate:** 100 to 300 MiB/s, billed on the full snapshot data size. The
  [pricing page](https://aws.amazon.com/ebs/pricing/) uses $0.0036 per GB at 300 MiB/s in an example
  that names no region. The quota is 5,000 MiB/s of concurrent requests per region, which is 16
  launches at that rate. The image holds 29.4 GiB of snapshot data.
- **Fast snapshot restore:** $0.75 per hour for each snapshot in each zone, for 720 hours.
- **VM time saved:** 2.5 minutes at about $0.39 per hour. That rate is the $0.2016 Linux price plus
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

Done on 2026-12-16, except step 4, which was skipped to save cost. The steps remain for the next
image change. They create billed AWS resources: get approval first. Use a region without another Spotlane install: servers before v0.4.1 delete
every VM tagged `spotlane-managed` that they have no record of. Check the vCPU quota first, because
many regions allow only 5.

1. **Build two images**, one from the released code and one from the new code. Note both AMI IDs.
   Build from a machine in the region: copying the agent over WinRM took 37 minutes from another
   continent.
2. **Launch without a control plane.** For each image, launch m7i.xlarge and t3a.large with a 128 GiB
   gp3 root volume, IMDSv2 required, shutdown behavior `terminate`, spread over two zones. Use
   [`images/tools/boot-report.ps1`](../images/tools/boot-report.ps1) as user data and upload its
   output to a presigned S3 `PUT` URL. User data cannot write to the serial console: it gets "The port
   'COM1' does not exist". The console output still shows when Windows was ready.
3. **Split the time.** Fill in the median of each phase, per image and type. Compare the disk read
   time with the length of the boot to see how much lazy loading costs.
4. **Try the initialization rate once.** Launch three more m7i.xlarge from the faster image with
   `VolumeInitializationRate=300`. Adopt it only if it saves more than its price.
5. **Run real jobs.** In a test stack, run five jobs per type on the faster image with
   `boot-report.ps1` as a step, and measure job queued to agent bootstrap as before.
6. **Clean up:** terminate the VMs, deregister both images, delete their snapshots and the stack.

The change was accepted because all of these hold:

| Criterion | Result |
|---|---|
| Median from job queued to bootstrap below 3 minutes on m7i.xlarge | yes: 1m31s |
| User data runs once per launch, in more than one zone | yes: one run in all seven boots that reported it, in two zones; still one after a restart (one VM) |
| The image built on an m7i boots on AMD (t3a) | yes, nine of nine |
| `cscript C:\Windows\System32\slmgr.vbs /xpr` reports an activated Windows | yes, without help, about two minutes after launch (one VM). The released image has a similar delay |
| `docker run` works | yes (one VM) |
| The volume has its full 128 GiB | yes |

If a later image fails one of these, set `aws_windows_generalize` back to `true` and evaluate Fast
Launch. The control plane's default `windowsBootLatency` for AWS is the measured 90 s from launch to
agent start; raise it for an image built with sysprep.
