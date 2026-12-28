# Spotlane on AWS (self-hosted installer)

`template.yaml` is a plain CloudFormation template that deploys the Spotlane control plane into
your AWS account, in one Region. Everything is pay-per-use, so an idle install costs almost nothing
(see [Cost](#cost)). Runner VMs are launched by the control plane, one per CI job, spot first. The
runner AMIs are built in your account by the stack itself (see [Runner images](#runner-images)).

```
CI webhook ──▶ Function URL ──▶ Lambda (spotlane-server + Lambda Web Adapter) ──▶ DynamoDB, S3, Secrets Manager
agent on VM ─▶ Function URL ─┘        ▲   ▲                  │
                                      │   │                  ├──▶ SQS (place/watch/reap) ──┐
         EventBridge Scheduler ───────┘   └──── SQS event source mapping ◀──────────────────┘
         rate(1 minute) tick                                 └──▶ EC2 RunInstances / TerminateInstances (runner VMs)
```

| Resource | Notes |
|---|---|
| `AWS::Lambda::Function` | arm64, container image from the stack's ECR repository by digest (or `ServerImageUri`), 60 s timeout, not in a VPC (no NAT needed). |
| `AWS::ECR::Repository` | Private copy of the server image (see [Server image](#server-image)): immutable tags, scan on push, AES256, keeps the last 5 images, deleted with its images on stack deletion. Not created with `ServerImageUri`. |
| `AWS::CodeBuild::Project` + `Custom::ServerImageCopy` | Copy `ServerSourceImage` (and `RunnerImageBuilderSourceImage`) into the stack's repositories with `crane` and return the copied digest. A small inline Python Lambda (`python3.13`) runs the build for CloudFormation. Not created with `ServerImageUri` and `RunnerImageBuild=false`. |
| Runner image build (`RunnerImageBuild=true`) | A second ECR repository with the image builder, a CodeBuild project that runs Packer, `Custom::RunnerImageBuild` (starts a build on create and on every builder image change) and a weekly `AWS::Scheduler::Schedule`. See [Runner images](#runner-images). |
| `AWS::Lambda::Url` | `AuthType: NONE`, buffered. Webhooks and agents call it. |
| `AWS::DynamoDB::Table` | Exactly `CreateTableInput` from the server (on-demand, `pk`/`sk`, GSIs `byOrgState`, `byState` and `byJobHistory`, projection `ALL`), plus TTL on `expiresAt` (the server's `TimeToLiveInput`; ephemeral entries and hourly spend buckets carry it in Unix seconds and DynamoDB deletes them after expiry, without consuming write capacity; spend buckets expire `platform.SpendRetention`, 400 days, after their hour). Retained on delete. |
| `AWS::SQS::Queue` ×2 | Standard queue, `DelaySeconds=0`, visibility 360 s, redrive to a DLQ after 5 receives, SSE-SQS. |
| `AWS::Lambda::EventSourceMapping` | Queue → function, `ReportBatchItemFailures`, batch 5, no batching window, max concurrency 10. |
| `AWS::Scheduler::Schedule` | `rate(1 minute)`, flexible window off, no retries (the next tick follows anyway). |
| `AWS::S3::Bucket` | Private (public access block, bucket-owner-enforced), SSE-S3, TLS-only policy, lifecycle: `telemetry/` 30 days, `bootstrap/` 7 days. Retained on delete. |
| `AWS::S3::Bucket` (cache) | Same settings. Lifecycle: `cache/` after `CacheRetentionDays`, unfinished multipart uploads after 1 day. Retained on delete. |
| `AWS::SecretsManager::Secret` | `token-key`, `internal-key`, `auth/admin-token` and `auth/session-keys` generated at deploy time (64 letters and digits). Empty placeholders for the CI provider's secrets and, for a confidential OIDC client, `auth/oidc-client-secret`; also for [metrics and alerts](#metrics-and-alerts) that need one. |
| `AWS::SSM::Parameter` | `/<stack>/server.yaml`, the server config (no secrets in it). |
| VPC (optional) | When `ExistingSubnetMap` is empty: one VPC, 2 or 3 public subnets (one per AZ, public IPv4 on launch), an internet gateway, an egress-only security group. With `CreatePrivateSubnets=true` also one private subnet per AZ, a route table, one NAT gateway and its Elastic IP. |
| IAM | Lambda execution role (least privilege, below), runner role + instance profile with no permissions, scheduler role (`lambda:InvokeFunction` on the function only), image copy roles (CodeBuild push to the stack's repositories only; custom resource runs that one build project and starts the runner image build), runner image build role (EC2 actions limited to resources tagged `spotlane-builder=installer`, SSM writes under the image path) and its scheduler role. |

## Why plain CloudFormation and not SAM

SAM would save about 40 lines (function URL permissions, event source, schedule), but it adds a
transform, which needs `CAPABILITY_AUTO_EXPAND` on every create and update and makes the processed
template differ from the file you review. Plain CloudFormation is what the console shows in the
quick-create page, `cfn-lint` validates it directly, and every permission is visible in the file.
The template only needs `CAPABILITY_IAM` (no named IAM resources).

## Before you deploy

1. **Server image.** Nothing to do: the release's `template.yaml` pins `ServerSourceImage` to the
   release's `ghcr.io/spotlane/spotlane-server@sha256:...` image, and the stack copies it into its
   own private ECR repository (see [Server image](#server-image)). The template on `main` has no
   pin; pass `ServerSourceImage` yourself. To use an image you already keep in private ECR in this
   Region, pass `ServerImageUri` instead and no copy happens.
2. **Runner image.** Nothing to do by default: the stack builds the runner AMIs in your account and
   points the control plane at them (see [Runner images](#runner-images)). The release's
   `template.yaml` pins `RunnerImageBuilderSourceImage`; with the template from `main`, pass it
   yourself. To bring your own AMI instead, pass `RunnerImageArm64` (and `RunnerImageX64`): an AMI ID
   or an SSM parameter that resolves to one, with `/usr/local/bin/spotlane` installed. SSM parameters
   must live under `RunnerImageParameterPrefix` (default `/spotlane/`) or be public
   `/aws/service/...` parameters; the control plane role can resolve only those.
3. **Spot service-linked role.** EC2 creates `AWSServiceRoleForEC2Spot` automatically only for
   console launches; for API launches it must already exist
   ([docs](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/service-linked-roles-spot-instance-requests.html)).
   Check with `aws iam get-role --role-name AWSServiceRoleForEC2Spot`; if it is missing, set
   `CreateSpotServiceLinkedRole=true` (stack creation fails if it already exists).
4. **CI app.** For GitHub, create the app with `spotlane github-app create` (see
   `deploy/github-app`). You need its App ID now; the webhook URL is a stack output, so update the
   app's webhook URL after the stack is created. For GitLab or Buildkite, see `deploy/gitlab` or
   `deploy/buildkite`.

## One-click launch

Host `template.yaml` in S3 and use a CloudFormation quick-create link
([format](https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/cfn-console-create-stacks-quick-create-links.html)):

```
https://<region>.console.aws.amazon.com/cloudformation/home?region=<region>#/stacks/create/review?templateURL=<url-encoded https://<bucket>.s3.<region>.amazonaws.com/spotlane/aws/template.yaml>&stackName=spotlane&param_CIProvider=github&param_GitHubAppId=<id>
```

Parameters given as `param_<Name>` prefill the form; the user still acknowledges `CAPABILITY_IAM`.
CLI equivalent (the template is larger than the 51,200-byte limit for an inline template body, so
`deploy` must upload it to an S3 bucket you own in the same Region):

```sh
aws cloudformation deploy --stack-name spotlane --template-file template.yaml --capabilities CAPABILITY_IAM \
  --s3-bucket <bucket in this Region> \
  --parameter-overrides CIProvider=github GitHubAppId=123456
```

With the template from `main`, add
`ServerSourceImage=ghcr.io/spotlane/spotlane-server@sha256:<digest of the release's -aws image>` and
`RunnerImageBuilderSourceImage=ghcr.io/spotlane/spotlane-image-builder@sha256:<digest>`.

## Parameters

| Parameter | Default | Meaning |
|---|---|---|
| `ServerSourceImage` | release's image (empty on `main`) | Server image to copy, by digest (`<registry>/<repo>@sha256:<hex>`): a linux/arm64 image or an index containing one. Ignored when `ServerImageUri` is set. |
| `ServerImageUri` | empty | Override: an image already in private ECR in this Region, tag or digest. Set it and nothing is copied (no repository, build project or custom resource is created). A template rule rejects the stack when both are empty. |
| `CIProvider` | `github` | `github`, `gitlab` or `buildkite`. Decides the `ci:` block and which secret placeholders exist. |
| `GitHubAppId` | `0` | GitHub App ID. |
| `GitLabBaseUrl` | `https://gitlab.com` | GitLab instance URL. |
| `RunnerImageArm64` | empty | `ami-…`, `resolve:ssm:…` or an SSM parameter name. Becomes image `ubuntu24-full-arm64`. Empty uses the built image `<RunnerImageParameterPrefix>images/ubuntu24-full-arm64`; required with `RunnerImageBuild=false`. |
| `RunnerImageX64` | empty | Same for x64 (`ubuntu24-full-x64`). Empty uses the built image; with `RunnerImageBuild=false`, empty means x64 jobs fail with "no image". |
| `RunnerImageParameterPrefix` | `/spotlane/` | SSM path the control plane may resolve images from. The build publishes under `<prefix>images/`, so end the prefix with `/`. |
| `RunnerImageBuild` | `true` | Build the runner AMIs in this account (see [Runner images](#runner-images)). `false` creates none of the build resources and requires `RunnerImageArm64`. |
| `RunnerImageBuilderSourceImage` | release's image (none on `main`) | Image builder container to copy, by digest, linux/amd64 or an index containing it. |
| `RunnerImageBuildSchedule` | `cron(0 3 ? * SUN *)` | EventBridge Scheduler expression (UTC) for the periodic rebuild; empty disables it. |
| `RunnerImageKeep` | `3` | AMIs kept per image; older ones built by this stack are deregistered and their snapshots deleted. |
| `RunnerImageBuildGpu` | `false` | Also build `ubuntu24-gpu-x64` and add it to the server. Builds on a `g4dn.xlarge`; needs 4 vCPU of the "Running On-Demand G and VT instances" quota. Runners need quota for their own GPU types (On-Demand and Spot are separate). |
| `RunnerImageBuildWindows` | `false` | Also build `windows25-full-x64` and add it to the server. Builds on an `m7i.xlarge` at the Windows rate and adds `ec2:GetPasswordData` to the build role. |
| `RunnerImageBuildSubnetId` | empty | Subnet for the temporary build VM. Empty uses the first created subnet; required with `ExistingSubnetMap`. |
| `PricingRegion` | `us-east-1` | Price List Query API endpoint (`us-east-1`, `eu-central-1`, `ap-south-1`). |
| `CreateSpotServiceLinkedRole` | `false` | See "Before you deploy". |
| `ExistingSubnetMap` | empty | `az=subnet-id` pairs, comma separated, for example `eu-west-1a=subnet-0abc,eu-west-1b=subnet-0def`. Empty creates the VPC. Subnets must give instances a route to the internet (public IP + IGW, or NAT). |
| `ExistingSecurityGroupIds` | empty | Runner security groups with existing subnets; empty uses the VPC default group. |
| `ExistingPrivateSubnetMap` | empty | With `ExistingSubnetMap`: `az=subnet-id` pairs for jobs labelled `private=true`. They need a route to a NAT gateway and must be in the same VPC as the security groups. |
| `CreatePrivateSubnets` | `false` | Created VPC only: private subnets and a NAT gateway for `private=true` jobs (see [Jobs without a public IP](#jobs-without-a-public-ip-privatetrue)). Needs a `VpcCidr` of `/16` or `/17`. |
| `VpcCidr` / `AvailabilityZoneCount` | `10.42.0.0/16` / `3` | Created VPC only; `/20` per subnet. Use 2 in Regions with two AZs. |
| `LambdaMemoryMB` | 512 | Function memory (CPU scales with it). |
| `QueueBatchSize` / `QueueMaxConcurrency` | 5 / 10 | SQS event source tuning. Concurrency caps parallel EC2 API calls. |
| `LogRetentionDays` / `TelemetryRetentionDays` | 14 / 30 | CloudWatch Logs retention / S3 `telemetry/` expiry. |
| `ObjectStorageCache` / `CacheRetentionDays` | `true` / 10 | S3 bucket for GitHub Actions jobs labelled `extras=s3-cache`, and the days before an entry expires. Created only with `CIProvider=github`; free until a job uses it. |
| `OidcIssuer` | empty | OpenID Connect issuer URL, exactly as the provider's discovery document states it. Empty: sign-in with the admin token only. |
| `OidcClientId` | empty | Client ID registered at the provider. Required with `OidcIssuer`. |
| `OidcConfidentialClient` | `false` | `true` creates `<stack>/auth/oidc-client-secret` and sets `clientSecretName`; `false` is a public client (PKCE only). |
| `OidcAllowedEmails` / `OidcAllowedDomains` / `OidcAllowedGroups` | empty | Comma-separated allow lists, no spaces around commas. With `OidcIssuer`, at least one is required (a template rule rejects the stack otherwise). A user must match every list category that is set: verified email in the emails or exact domain list, and a value of the `groups` claim in the groups list. |
| `OtlpEndpoint` | empty | `https` base URL of an OTLP/HTTP metrics receiver. Empty sends no metrics. See [Metrics and alerts](#metrics-and-alerts). |
| `OtlpTemporality` | `cumulative` | `cumulative` or `delta`, whichever the receiver expects. |
| `OtlpHeaders` | `false` | `true` creates `<stack>/telemetry/otlp-headers` for the receiver's authentication headers. Needs `OtlpEndpoint`. |
| `OtlpResourceAttributes` | empty | Extra resource attributes, `key=value` pairs separated by commas, for example `deployment.environment.name=prod,team=ci`. Use each key once: a repeated key stops the control plane at start. Needs `OtlpEndpoint`. |
| `AlertsSlack` | `false` | `true` sends alerts to Slack and creates `<stack>/alerts/slack-webhook-url`. |
| `AlertsWebhookUrl` | empty | `https` URL that receives alerts as signed POST requests; creates `<stack>/alerts/webhook-signing-secret`. |
| `AlertsEmailHost` / `AlertsEmailPort` | empty / 587 | SMTP server for alert email. Empty host sends none. |
| `AlertsEmailFrom` / `AlertsEmailTo` | empty | Sender, and comma-separated recipients without spaces. Both required with `AlertsEmailHost`. |
| `AlertsEmailUsername` | empty | SMTP user name; creates `<stack>/alerts/smtp-password`. Empty sends without authentication. |

Runner VMs run only in the stack's Region (`clouds.aws.regions` = stack Region). More Regions need a
network per Region and are not covered by this template yet.

## Server image

Lambda runs container images only from a private Amazon ECR repository in the function's Region
([Lambda container images](https://docs.aws.amazon.com/lambda/latest/dg/images-create.html)), and
"AWS Lambda doesn't support pulling container images from Amazon ECR using a pull through cache
rule" ([pull through cache](https://docs.aws.amazon.com/AmazonECR/latest/userguide/pull-through-cache.html)).
The release image lives in the public GitHub Container Registry, so the stack copies it:

```
ServerSourceImage (ghcr.io/...@sha256:A)
  └─▶ Custom::ServerImageCopy (inline Python Lambda)
        ├─ tag sha256-A already in the repository? → return its digest, no build
        └─ codebuild:StartBuild (crane copy) ─▶ ECR <stack repo>:sha256-A ─▶ ecr:DescribeImages → digest D
ServerFunction ImageUri = <stack repo URI>@D
```

- **Tool: `crane` v0.22.1** ([go-containerregistry](https://github.com/google/go-containerregistry/releases/tag/v0.22.1)),
  downloaded by the build and checked against its SHA-256 (`0ab7a1d6…cda0`, the value in the
  release's `checksums.txt`) before it is extracted. None of `crane`, `skopeo` or `regctl` is in
  the CodeBuild images (checked in
  [aws-codebuild-docker-images](https://github.com/aws/aws-codebuild-docker-images), `al/x86_64/standard/5.0`).
  Docker is, but `docker pull/push` needs privileged mode (the build container gets the Docker
  daemon's host privileges), unpacks every layer to disk and may rewrite the manifest. `crane copy`
  is a registry-to-registry copy that needs no daemon and pushes the manifest bytes unchanged, so a
  single-platform image keeps the digest it was released and signed with.
- **Integrity.** `ServerSourceImage` must be a digest reference (parameter pattern). The copy fetches
  by digest, and go-containerregistry checks every manifest and blob against its digest, so the copy
  cannot differ from what the release pinned. The build also rejects a source whose config is not
  `linux/arm64`.
- **Indexes.** The copy uses `--platform linux/arm64`: a single-platform image is copied as is (same
  digest); an index (for example one with build attestations) is resolved to its linux/arm64 image
  and only that image is copied, because Lambda does not accept multi-architecture images. The
  repository tag is always `sha256-<hex of ServerSourceImage>`, the stored digest is whatever was
  copied, and the function uses that digest.
- **Lambda references the image by digest**, never by tag, so an update of `ServerSourceImage` is a
  new `ImageUri`, which CloudFormation applies as a function code update; a tag cannot be moved under
  it (and tags are immutable anyway).
- **Build:** CodeBuild `LINUX_CONTAINER` / `BUILD_GENERAL1_SMALL`, image
  `aws/codebuild/amazonlinux-x86_64-standard:5.0`, not privileged, no VPC, 8 min build timeout, 5 min
  queue timeout. The copy is network-bound, so the build host's architecture does not matter.
  `arm1.small` is a little cheaper per minute (about $0.0034 vs $0.005,
  [CodeBuild cost blog](https://aws.amazon.com/blogs/devops/strategies-to-optimize-the-costs-of-your-builds-on-aws-codebuild))
  but `ARM_CONTAINER` is not offered in every Region ([compute types](https://docs.aws.amazon.com/codebuild/latest/userguide/build-env-ref-compute-types.html));
  CodeBuild on Lambda compute is cheaper still but exists in ten Regions only
  ([Lambda compute](https://docs.aws.amazon.com/codebuild/latest/userguide/lambda.html)).
- **Custom resource.** Create and Update look the tag up first (re-deploys and rollbacks to an image
  that is still there run no build), otherwise start the build with `SOURCE_IMAGE` and `DEST_TAG`
  overrides and poll every 15 s. The function times out at 900 s (the Lambda maximum); it stops the
  build and reports `FAILED` when less than 60 s remain, and build plus queue timeouts (13 min) fit
  inside that. Every path, including exceptions, sends a response to the presigned `ResponseURL`
  itself (stdlib `urllib`; the documented `cfnresponse` module is available for inline code too
  ([cfn-response](https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/cfn-lambda-function-code-cfnresponsemodule.html)),
  but its `send` only logs failures). `ServiceTimeout: 960` makes CloudFormation give up after 16
  minutes instead of the default hour if the function dies without answering
  ([ServiceTimeout](https://docs.aws.amazon.com/AWSCloudFormation/latest/TemplateReference/aws-resource-cloudformation-customresource.html)).
  Delete does nothing: old copies stay for rollback until the lifecycle policy expires them, and
  stack deletion removes the repository with its images. `python3.13` is supported until June 2029
  ([runtimes](https://docs.aws.amazon.com/lambda/latest/dg/lambda-runtimes.html)).
- **Repository.** Immutable tags, scan on push (basic scanning; if the registry is configured for
  enhanced scanning, the registry setting applies), AES256, lifecycle keeps the last 5 images.
  `DeletionPolicy: Delete` with `EmptyOnDelete: true`: the repository only holds copies of public,
  digest-pinned images that the stack can copy again, and retaining it would leave a billed
  repository behind that nothing in the stack refers to. The repository policy allows
  `lambda.amazonaws.com` to pull only for this stack's server function (`aws:SourceArn`), the
  statement Lambda would otherwise try to add on its own; the execution role's `PullServerImage`
  grant alone would also be enough for a same-account repository
  ([ECR permissions](https://docs.aws.amazon.com/lambda/latest/dg/images-create.html#gettingstarted-images-permissions)).
- **Override.** With `ServerImageUri` set, the repository, build project, custom resource and their
  roles are not created and the function uses `ServerImageUri` as given (air-gapped accounts, a
  private mirror, or your own build). For images from another account the repository policy must
  allow this account, as Lambda requires for cross-account images.

## Runner images

The stack builds the runner AMIs in your own account; Spotlane hosts no AMIs. With the defaults
(`RunnerImageBuild=true`, `RunnerImageArm64` and `RunnerImageX64` empty) the control plane uses the
parameters `<RunnerImageParameterPrefix>images/ubuntu24-full-arm64` and `.../ubuntu24-full-x64`
(`/spotlane/images/...` by default). Explicit `RunnerImageArm64`/`RunnerImageX64` values always win.

```
RunnerImageBuilderSourceImage (ghcr.io/...spotlane-image-builder@sha256:B)
  └─▶ Custom::ServerImageCopy (same function and copy project as the server image, linux/amd64)
        └─▶ ECR <builder repo>@D ─▶ CodeBuild project <stack>-runner-images (image <builder repo>@D)
Custom::RunnerImageBuild (stack create, builder digest or parameter path change) ─┐
EventBridge Scheduler (RunnerImageBuildSchedule, weekly)                          ├─▶ codebuild:StartBuild
aws codebuild start-build --project-name <stack>-runner-images (manual)           ─┘
  /opt/spotlane/run.sh: packer build x64 + arm64 in parallel ─▶ AMIs tagged spotlane-builder=installer
    ─▶ ssm:PutParameter <prefix>images/<image> (String, aws:ec2:image) ─▶ prune to RunnerImageKeep
```

- **When it builds.** On stack create; on every update that changes the builder image (each release
  pins a new one, so every upgrade rebuilds) or the parameter path; weekly on
  `RunnerImageBuildSchedule` to pick up Ubuntu security updates; and on demand with the
  `RunnerImageRebuildCommand` output:
  `aws codebuild start-build --region <region> --project-name <stack>-runner-images`.
  Follow it in the CodeBuild console or in the log group `/aws/codebuild/<stack>-runner-images`.
- **The stack does not wait for the build.** `Custom::RunnerImageBuild` calls `StartBuild` and
  reports success right away (Delete always succeeds and leaves a running build alone). A build takes
  roughly 30 to 60 minutes; until the first one publishes its parameters, jobs on a fresh install
  cannot start a runner. A failed build leaves the previous parameters in place, so runners keep
  using the last good AMIs.
- **Build environment.** CodeBuild `LINUX_CONTAINER` / `BUILD_GENERAL1_SMALL` running the copied
  builder image (pulled with the service role), not privileged, not in a VPC, 240 min build timeout,
  60 min queue timeout. Environment: `SPOTLANE_CLOUD=aws`,
  `SPOTLANE_IMAGES="ubuntu24-full-x64 ubuntu24-full-arm64"` (plus the opt-in images), `SPOTLANE_KEEP=<RunnerImageKeep>`,
  `SPOTLANE_AWS_PARAMETER_PREFIX=<RunnerImageParameterPrefix>images`, `PKR_VAR_aws_region=<stack
  Region>`, `PKR_VAR_aws_subnet_id=<build subnet>`. Packer uses the CodeBuild container credentials.
- **Network requirement.** Packer launches one temporary instance per image (`c7i.large` and
  `c7g.large`, 10 GiB gp3), opens SSH only from the CodeBuild build's public IP in a temporary
  security group, and connects to the instance's public IP. The build subnet must therefore assign
  public IPv4 addresses on launch and route `0.0.0.0/0` to an internet gateway. The subnets the
  stack creates do; with `ExistingSubnetMap` (often private subnets behind NAT) a template rule
  requires `RunnerImageBuildSubnetId`, a public subnet in this Region (it may be in another VPC).
  Without such a subnet, set `RunnerImageBuild=false` and bring your own images.
- **Retention.** Each build keeps the newest `RunnerImageKeep` AMIs per image that carry
  `spotlane-builder=installer` and never deletes the AMI a parameter currently points at.
- **Disabling.** `RunnerImageBuild=false` removes the builder repository, build project, trigger
  and schedule (existing AMIs and parameters stay). Set `RunnerImageArm64` (required) and
  optionally `RunnerImageX64` in the same update, for example to the parameter names the build
  wrote, to keep using the last built AMIs. `RunnerImageBuildSchedule=""` keeps install and upgrade
  builds but drops the weekly one.
- **Limits.** The build role relies on Packer tagging the instance, volumes, network interface,
  key pair, security group, AMI and snapshots when it creates them, which Packer skips in the AWS
  China and GovCloud partitions (GovCloud: AMIs and snapshots only), so the build is not supported
  there. If EBS encryption by default uses a customer managed key, grant the build role
  `kms:CreateGrant`, `kms:Decrypt`, `kms:DescribeKey`, `kms:GenerateDataKeyWithoutPlainText` and
  `kms:ReEncrypt*` on it.

## Authentication

The web UI and `/api/v1` require sign-in (the server refuses to start on AWS without an `auth`
block). The template writes this block into `server.yaml`:

```yaml
auth:
  adminTokenSecretName: auth/admin-token
  sessionKeySecretName: auth/session-keys
  issuer: "https://login.example.com/tenant/v2.0"   # only when OidcIssuer is set
  clientID: "spotlane"
  clientSecretName: auth/oidc-client-secret          # only when OidcConfidentialClient=true
  allowedDomains: ["example.com"]
```

- **Admin token** (`<stack>/auth/admin-token`): 64 random letters and digits, inside the server's
  32 to 512 character range. It is a standing break-glass credential: use it as
  `Authorization: Bearer <token>` for scripts, or at `<ControlPlaneURL>/auth/token-login` in a
  browser. Writing CI secrets from the setup wizard requires an admin-token session.
- **Session keys** (`<stack>/auth/session-keys`): the server reads one base64 key of at least 32
  bytes per line. 64 letters and digits are valid standard base64 (length a multiple of 4, every
  character in the base64 alphabet) and decode to 48 bytes. Pre-creating the secret avoids the race
  where two cold instances each generate a key. The server rotates it with `PutSecretValue`.
- **OIDC** is optional. The redirect URI to register at the provider is the `OidcRedirectURI`
  output (`<ControlPlaneURL>/auth/callback`). Because the Function URL exists only after the stack
  is created, create the stack without OIDC first, register the client with that redirect URI,
  then update the stack with the `Oidc*` parameters.

## After the stack is created

1. Retrieve the admin token (it never appears in outputs):

   ```sh
   aws secretsmanager get-secret-value --secret-id spotlane/auth/admin-token --query SecretString --output text
   ```

   Optional hardening: the server also accepts `sha256:<64 hex>` of the token, so a reader of the
   secret cannot replay it. Keep the raw token elsewhere, then
   `aws secretsmanager put-secret-value --secret-id spotlane/auth/admin-token --secret-string "sha256:$(printf %s "$TOKEN" | shasum -a 256 | cut -d' ' -f1)"`.
   Rotate the token after break-glass use the same way; the server re-reads it within a minute.
2. Put the CI secrets (the placeholders are empty; the server will not start until they hold a
   value). With the default stack name `spotlane`:

   ```sh
   aws secretsmanager put-secret-value --secret-id spotlane/github/private-key --secret-string file://app.private-key.pem
   aws secretsmanager put-secret-value --secret-id spotlane/github/webhook-secret --secret-string '<webhook secret>'
   ```

   GitLab: `spotlane/gitlab/api-token`, `spotlane/gitlab/webhook-secret`. Buildkite:
   `spotlane/buildkite/webhook-secret`, `spotlane/buildkite/agent-token`, and optionally
   `spotlane/buildkite/api-token` (REST API token with `read_build_logs` for failure triage, and
   `read_builds` and `write_builds` to retry jobs whose machine was lost; leave it empty to skip both).
   You can also enter them in the setup wizard while signed in with the admin token; the control
   plane role can write exactly these secrets.
3. Optional OIDC: register a client at your provider with the `OidcRedirectURI` output as redirect
   URI, update the stack with `OidcIssuer`, `OidcClientId`, at least one allow list and, for a
   confidential client, `OidcConfidentialClient=true`; then
   `aws secretsmanager put-secret-value --secret-id spotlane/auth/oidc-client-secret --secret-string '<client secret>'`.
4. Set the CI webhook URL to the `WebhookURL` output (`https://<id>.lambda-url.<region>.on.aws/webhooks/<provider>`).
5. Optional: attach policies to `RunnerRoleArn` if jobs need AWS access (it has none).

## Metrics and alerts

Both are off by default, and then `server.yaml` has no `telemetry` or `alerts` section. A server
older than these settings refuses the sections at start, so upgrade the server image before (or
together with) turning them on. Alert rules (daily budget, muted alerts, cost reports) are not
installer settings: set them under `alerts:` in the organization's `spotlane.yml`.

```sh
aws cloudformation deploy --stack-name spotlane --template-file deploy/aws/template.yaml \
  --s3-bucket <artifact bucket> --capabilities CAPABILITY_IAM \
  --parameter-overrides OtlpEndpoint=https://otlp.example.com OtlpHeaders=true AlertsSlack=true
```

or set the same parameters in the console with "Update stack". Each feature that needs a secret
creates an empty one under `<stack>/`, which the control plane role can read and write:

| Secret | Value | While unset |
|---|---|---|
| `telemetry/otlp-headers` | one `Name=Value` header per line, or separated by commas. A comma or a percent sign inside a value must be percent-encoded (`%2C`, `%25`) | exports go out without headers |
| `alerts/slack-webhook-url` | the [incoming webhook](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/) URL (`https://hooks.slack.com/…` or `https://hooks.slack-gov.com/…`) | Slack alerts fail |
| `alerts/webhook-signing-secret` | any random string, for example `openssl rand -hex 32`. `X-Spotlane-Alert-Signature` is then `v1=` and the hex HMAC-SHA256 of `<X-Spotlane-Alert-Timestamp>.<body>` | requests are sent unsigned |
| `alerts/smtp-password` | the SMTP password | email alerts fail |

Enter the values on the dashboard's Settings page, signed in with the admin token, or with the CLI:

```sh
aws secretsmanager put-secret-value --secret-id spotlane/telemetry/otlp-headers --secret-string 'api-key=<key>'
aws secretsmanager put-secret-value --secret-id spotlane/alerts/slack-webhook-url --secret-string '<webhook URL>'
```

No redeploy is needed: alert secrets are read for every message, headers are cached for up to 5
minutes.

**Backends.** Metrics go out once a minute with the tick as OTLP over HTTP (protobuf, gzip) to
`<endpoint>/v1/metrics`; an endpoint that already ends in `/v1/metrics` is used as is.

| Backend | Endpoint | Temporality | Headers secret |
|---|---|---|---|
| [Grafana Cloud](https://grafana.com/docs/grafana-cloud/send-data/otlp/send-data-otlp/) | `https://otlp-gateway-<region>.grafana.net/otlp` | `cumulative` | `Authorization=Basic <base64 of instance-id:token>` |
| [Datadog](https://docs.datadoghq.com/opentelemetry/setup/otlp_ingest/metrics/) | `https://otlp.datadoghq.com` (use your site's host) | `delta` | `dd-api-key=<API key>` |

Datadog accepts only delta sums and histograms: it answers a cumulative export with success and
drops those metrics. Use `delta` for any backend with that rule, `cumulative` for
Prometheus-style ones.

**Network.** The function runs outside any VPC and so
[has internet access](https://docs.aws.amazon.com/lambda/latest/dg/configuration-vpc-internet.html)
whichever network parameters the runners use. It must reach the OTLP
endpoint, `hooks.slack.com`, the alert webhook's host (all HTTPS) and the SMTP host on its port.
Email always uses TLS: implicit on port 465, STARTTLS (required) on any other port.
[AWS blocks port 25](https://repost.aws/knowledge-center/ec2-port-25-throttle) from Lambda by
default; use 587 or 465.

**Limits.** `OtlpEndpoint` must be `https` here (the server also accepts `http` without headers, but
template rules cannot compare the two). URLs need a host name or an IPv4 address; IPv6 literals are
rejected. Use each key of `OtlpResourceAttributes` once: a template pattern cannot detect a repeated
key, and the server refuses to start with one, which stops the whole control plane until you
correct the parameter.

`server.yaml` is an SSM parameter with the
[Intelligent-Tiering](https://docs.aws.amazon.com/systems-manager/latest/userguide/ps-default-tier.html)
tier: free up to 4 KB, which covers an ordinary configuration with every feature on. Values close to
the maximum lengths together with OIDC sign-in can pass 4 KB; Parameter Store then turns it into an
advanced parameter (up to 8 KB, [$0.05 per month](https://aws.amazon.com/systems-manager/pricing/)
plus $0.05 per 10,000 reads or writes; the server reads it once per start). An advanced parameter
[cannot go back](https://docs.aws.amazon.com/systems-manager/latest/APIReference/API_PutParameter.html)
to the free tier when the config shrinks, short of deleting and recreating it. The same settings
must also fit the 4 KB of environment variables of the function, which very long `Oidc*` lists can
exceed; the stack update then fails.

`AlertsWebhookUrl` is stored in plain text in that parameter and in the function's
`SPOTLANE_CONFIG_REVISION` environment variable, where everyone who can view the function's
configuration sees it. Do not put a token in it.

**Turning a feature off deletes its secret.** `OtlpHeaders=false`, `AlertsSlack=false`, or an empty
`OtlpEndpoint`, `AlertsWebhookUrl` or `AlertsEmailUsername` removes the secret from the stack, and
CloudFormation deletes it
[without a recovery window](https://docs.aws.amazon.com/AWSCloudFormation/latest/TemplateReference/aws-attribute-deletionpolicy.html).
Turning the feature on again creates an empty secret, so the value must be entered again.

## How queue and tick events reach the server

### What Lambda Web Adapter does (resolved from its source, v1.1.0)

Lambda Web Adapter (LWA) runs as an extension inside the image and turns every Lambda invocation
into an HTTP request to the server on `127.0.0.1:8080`
([README](https://github.com/awslabs/aws-lambda-web-adapter), `src/lib.rs`
`Adapter::fetch_response`; event parsing in
[lambda_http](https://github.com/awslabs/aws-lambda-rust-runtime/tree/main/lambda-http) `deserializer.rs`,
`request.rs`, `response.rs`):

1. The event JSON is tried, in order, as API Gateway REST, API Gateway HTTP (payload v2, which is
   also the Function URL format), ALB, WebSocket and VPC Lattice. Each of those shapes requires a
   `requestContext` object. Anything else is a **pass-through** event.
2. A pass-through event becomes `POST <AWS_LWA_PASS_THROUGH_PATH>` (default `/events`) with
   `Content-Type: application/json` and the **raw event JSON as the body**, unchanged.
3. On every request LWA sets `x-amzn-request-context` (and `x-amzn-lambda-context`) with
   `HeaderMap::insert`, which **replaces** any client-supplied header of the same name. For a
   pass-through event the request context is the unit enum variant `RequestContext::PassThrough`
   serialized by an untagged serde enum, i.e. the header value is exactly `null`. For a Function
   URL request it is the HTTP API v2 request context, a JSON object (`accountId`, `apiId`,
   `domainName`, `http`, `requestId`, ...).
4. The response to a pass-through event ignores the HTTP status code. If the response body is
   text (Content-Type `application/json`, `text/*`, `+json`, ...), it is parsed as JSON and
   returned as the function result; invalid JSON or a binary body (any other Content-Type) becomes
   `null`. If the server drops the connection or the invocation times out, the invocation fails.

So with `AWS_LWA_PASS_THROUGH_PATH=/internal/v1/aws/events`:

| Source | Invocation | Request the server sees |
|---|---|---|
| SQS event source mapping | synchronous, event `{"Records":[{messageId, receiptHandle, body, attributes, messageAttributes, md5OfBody, eventSource:"aws:sqs", eventSourceARN, awsRegion}, ...]}` | `POST /internal/v1/aws/events`, body = that JSON, `x-amzn-request-context: null` |
| EventBridge Scheduler | Lambda `Invoke` templated target, payload = the schedule's `Input` with context attributes substituted | `POST /internal/v1/aws/events`, body = `{"spotlane":"tick","scheduleArn":"arn:aws:scheduler:…:schedule/default/<stack>-tick","scheduledTime":"2026-…Z","executionId":"…"}`, `x-amzn-request-context: null` |
| Function URL (anyone on the internet) | HTTP API v2 event | the requested method and path (including `/internal/v1/aws/events` if someone POSTs it), `x-amzn-request-context: {"accountId":…,"http":{…},…}` |

The tick `Input` deliberately has no `requestContext` key, so LWA never mistakes it for an HTTP
event (a unit test asserts this). Context attributes: [Scheduler docs](https://docs.aws.amazon.com/scheduler/latest/UserGuide/managing-schedule-context-attributes.html);
Lambda templated target and `lambda:InvokeFunction` role: [docs](https://docs.aws.amazon.com/scheduler/latest/UserGuide/managing-targets-templated.html).

**Distinguishing internal invocations from public requests.** Only principals with
`lambda:InvokeFunction` on the function can produce a non-HTTP invocation: the event source
mapping (the function's own role), the scheduler role, and your account admins. The public
resource policy allows `lambda:InvokeFunction` only with `lambda:InvokedViaFunctionUrl=true`
([function URL auth](https://docs.aws.amazon.com/lambda/latest/dg/urls-auth.html)), and every Function
URL request reaches the server with a non-null `x-amzn-request-context` that the caller cannot
override. Therefore `x-amzn-request-context == "null"` on `POST /internal/v1/aws/events` is a
platform-verified "came from a direct invoke" signal. Defense in depth on top of it: SQS records
must come from the configured queue ARN and carry a valid HMAC message attribute; tick events must
name the configured schedule ARN and a recent `scheduledTime`.

**Batches and partial failure.** With `FunctionResponseTypes: [ReportBatchItemFailures]`, Lambda
deletes every message of the batch except those listed in
`{"batchItemFailures":[{"itemIdentifier":"<messageId>"}]}`; an empty list or a `null` response is
full success; invalid JSON, an empty/unknown `itemIdentifier`, or a function error fails the whole
batch ([docs](https://docs.aws.amazon.com/lambda/latest/dg/services-sqs-errorhandling.html)).
Because LWA turns a non-JSON body into `null` (= success, messages deleted), the server **must**
answer with `Content-Type: application/json`. `AWS_LWA_ERROR_STATUS_CODES` is left unset so that
public HTTP responses keep their status codes; the events endpoint never relies on status codes.
Failed messages reappear after the visibility timeout (360 s = 6 × function timeout, as the
[SQS event source docs](https://docs.aws.amazon.com/lambda/latest/dg/services-sqs-configure.html)
recommend) and go to the DLQ after 5 receives.

**Async tick retries.** `AWS::Lambda::EventInvokeConfig` sets 0 retries and 60 s max age for
asynchronous invocations, and the schedule has 0 retries, so a failed tick is simply replaced by
the next one. The Scheduler docs do not state whether the Lambda templated target invokes
synchronously or asynchronously; both settings are harmless either way.

## Server changes required

The template is written against these changes; none of them is in `spotlane-server` today.

### 1. Read `server.yaml` from SSM Parameter Store

The config contains the Function URL, and the Function URL is created from the function, so the
config cannot be an environment variable of that function (circular dependency). It is an SSM
`String` parameter (Intelligent-Tiering: free up to 4 KB, advanced up to 8 KB; the rendered config is
~1 KB, about 4.6 KB with OIDC and every metrics and alert setting at its maximum length, and a test
enforces the limit). Change `cmd/spotlane-server/main.go`:

- If `SPOTLANE_SERVER_CONFIG_SSM_PARAMETER` is set, call `ssm:GetParameter` with that name (region
  from `AWS_REGION`, credentials from the default chain) and pass `Parameter.Value` to
  `app.LoadConfig`; otherwise keep the file path behaviour (`-config` / `SPOTLANE_SERVER_CONFIG`).
- New dependency `github.com/aws/aws-sdk-go-v2/service/ssm` (same SDK family as the existing AWS
  clients; needs the separate dependency review required by ENGINEERING.md). Alternative without a
  new module: store the config as a Secrets Manager secret (client already present), at
  $0.40/month more.
- `SPOTLANE_CONFIG_REVISION` is set by the template only to force new execution environments when
  any config input changes; the server ignores it.

### 2. Container image with Lambda Web Adapter

The repo has no Dockerfile yet. The image must contain the adapter as an extension and run as a
plain HTTP server ([LWA README](https://github.com/awslabs/aws-lambda-web-adapter)):

```dockerfile
FROM public.ecr.aws/awsguru/aws-lambda-adapter:1.1.0 AS lwa
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=lwa /lambda-adapter /opt/extensions/lambda-adapter
COPY bin/spotlane-server /usr/local/bin/spotlane-server
ENTRYPOINT ["/usr/local/bin/spotlane-server"]
```

Build for `linux/arm64` only (Lambda rejects multi-architecture images). The template sets
`AWS_LWA_PORT=8080`, `AWS_LWA_READINESS_CHECK_PATH=/healthz`, `SPOTLANE_ADDR=127.0.0.1:8080`.

### 3. AWS events endpoint: `POST /internal/v1/aws/events`

Registered only when `platform.kind == aws` (or when `SPOTLANE_AWS_QUEUE_ARN` is set), in
`internal/server`:

1. **Platform check.** `r.Header.Get("X-Amzn-Request-Context") == "null"`, else `404` (do not
   reveal the endpoint to Function URL callers). Read at most 6 MB (Lambda synchronous payload
   limit).
2. **Dispatch** on the JSON body:
   - `Records` present: SQS batch. For each record, concurrently (bounded, e.g. 10) and with a
     context deadline taken from `x-amzn-lambda-context` `deadline` minus a margin:
     - `eventSource == "aws:sqs"` and `eventSourceARN == $SPOTLANE_AWS_QUEUE_ARN`, else failure;
     - `sig.Verify(internalKey, messageAttributes["X-Spotlane-Signature"].stringValue, []byte(body), now, HMACAuth.MessageAge)`
       (8-day window), else failure;
     - `json.Unmarshal(body, &platform.Message)` then `Core.HandleMessage`; `nil` or
       `core.ErrIgnored` is success, any other error is a failure.
     - Respond `200`, `Content-Type: application/json`,
       `{"batchItemFailures":[{"itemIdentifier":"<messageId>"},...]}` (empty list when all
       succeeded). Poison messages (bad signature, bad JSON, `ErrBadRequest`) are reported as
       failures too, so they end up in the DLQ after 5 receives instead of disappearing.
   - `spotlane == "tick"`: require `scheduleArn == $SPOTLANE_AWS_TICK_SCHEDULE_ARN` and
     `scheduledTime` within `sig.DefaultSkew` (5 min) of now, then `Core.Tick`; respond
     `200 application/json` with the `TickReport`.
   - anything else: log and respond `200 {}` (only principals with `lambda:InvokeFunction` can
     send it).
3. The existing `/internal/v1/messages` and `/internal/v1/tick` stay unchanged for GCP/Azure; on
   AWS nothing calls them and they remain HMAC-protected.

Tick authentication is the platform check plus the schedule ARN and time; Scheduler cannot compute
an HMAC, and the tick is idempotent. This is the AWS form of "platform-verified caller" in
DESIGN.md §3.

### 4. Sign queue messages (the signer hook from DESIGN.md §6)

`internal/platform/aws.Queue.Enqueue` must add an SQS message attribute
`X-Spotlane-Signature` (`DataType: String`, value `sig.Sign(internalKey, body, now)` over the exact
`MessageBody`). The internal key is read from Secrets after the platform is built, so `app.build`
needs to install the signer after `b.key(ctx, SecretInternalKey)` (for example
`Queue.SetSigner(func([]byte) string)` or passing the key into `plataws.New`). SQS attribute names
allow letters, digits, `-`, `_`, `.`
([SendMessage](https://docs.aws.amazon.com/AWSSimpleQueueService/latest/APIReference/API_SendMessage.html)).

### 5. Smaller items

- Secret names `github/webhook-secret`, `gitlab/webhook-secret`, `buildkite/webhook-secret` and
  `alerts/webhook-signing-secret` end with a hyphen followed by six characters (`-secret`), which the Secrets Manager docs say not
  to do because of partial-ARN ambiguity
  ([CreateSecret Name](https://docs.aws.amazon.com/secretsmanager/latest/apireference/API_CreateSecret.html)).
  Lookups by full name are expected to work, but renaming (e.g. `webhook-token`) removes the risk.
  The template uses the current names (a test pins them to `internal/app/build.go`).
- `controlPlaneURL` is the Function URL without the trailing slash.

## IAM: what the control plane role can do

Derived from the calls in `internal/platform/aws` and `internal/cloud/aws`; a unit test pins the
list.

| Statement | Actions | Resource / condition | Used by |
|---|---|---|---|
| Logs | `logs:CreateLogStream`, `logs:PutLogEvents` | the function's log group | Lambda runtime |
| PullServerImage | `ecr:BatchGetImage`, `ecr:GetDownloadUrlForLayer` | the stack's repository, or the repository in `ServerImageUri` | Lambda image pull |
| ReadConfig | `ssm:GetParameter` | `/<stack>/server.yaml` | server change 1 |
| Store | `dynamodb:GetItem`, `PutItem`, `UpdateItem`, `Query` | table and its indexes | `Store` |
| Enqueue | `sqs:SendMessage` | queue | `Queue.Enqueue` |
| ConsumeQueue | `sqs:ReceiveMessage`, `DeleteMessage`, `GetQueueAttributes` | queue | event source mapping (Lambda polls with the function role) |
| Secrets | `secretsmanager:GetSecretValue` | `secret:<stack>/*` | `Secrets.Get` |
| WriteSecrets | `secretsmanager:PutSecretValue` | the ARNs of `auth/session-keys` and the enabled CI provider's, metrics and alert secrets | `Secrets.Put`: session-key rotation, setup wizard and Settings page `POST /api/v1/setup/secrets` |
| BlobObjects / BlobList | `s3:GetObject`, `PutObject`, `DeleteObject` / `s3:ListBucket` | bucket objects / bucket | `Blobs` (`ListBucket` makes a missing key a 404 instead of 403) |
| CacheObjects / CacheList | `s3:GetObject`, `PutObject`, `DeleteObject`, `AbortMultipartUpload` / `s3:ListBucket` | `cache/*` in the cache bucket / cache bucket | `CacheBucket`, with `ObjectStorageCache=true` only. Runner VMs get presigned URLs, no role |
| Discover | `ec2:DescribeInstanceTypes`, `DescribeSpotPriceHistory`, `DescribeImages`, `DescribeInstances`, `DescribeSnapshots`, `pricing:GetProducts` | `*` (these actions have no resource-level permissions) | offerings, root device, `ListManaged` |
| LaunchTaggedOnly | `ec2:RunInstances` | `instance/*`, `volume/*` with `aws:RequestTag/spotlane-managed = true` | `Launch` |
| LaunchSupportingResources | `ec2:RunInstances` | images, subnets, security groups, network interfaces, spot requests in this Region/account | `Launch` |
| TagOnLaunch | `ec2:CreateTags` | instance, volume, spot request, only with `ec2:CreateAction = RunInstances` | tag-on-create |
| TerminateManagedOnly | `ec2:TerminateInstances` | instances tagged `spotlane-managed = true` | `Terminate`, reaper |
| RestoreManagedSnapshots | `ec2:RunInstances` | snapshots tagged `spotlane-managed = true` | sticky disk restored at launch |
| SnapshotManagedVolumes, CreateTaggedSnapshots | `ec2:CreateSnapshot` | source volume tagged `spotlane-managed = true`; new snapshot with the same request tag | sticky disk save |
| TagOnSnapshot | `ec2:CreateTags` | snapshots, only with `ec2:CreateAction = CreateSnapshot` | tag-on-create |
| DeleteManagedSnapshots | `ec2:DeleteSnapshot` | snapshots tagged `spotlane-managed = true` | sticky disk retention |
| StopStartManagedOnly | `ec2:StopInstances`, `ec2:StartInstances` | instances tagged `spotlane-managed = true` | stopped standbys of warm pools |
| PassRunnerRole | `iam:PassRole` | runner role, `iam:PassedToService = ec2.amazonaws.com` | instance profile on launch |
| ResolveRunnerImageParameters | `ssm:GetParameter`, `ssm:GetParameters` | `parameter/aws/service/*`, `parameter<RunnerImageParameterPrefix>*` | the server resolves parameter image references to AMI IDs with `GetParameter`; `GetParameters` covers `resolve:ssm:` pass-through when no SSM client is configured |

`Secrets.Put` tries `PutSecretValue` first and calls `CreateSecret` only when the secret does not
exist; every writable secret is created by the template, so `CreateSecret` is not granted. The
wizard also lists the other CI providers' secret names as writable; writing those fails with
`secret_write_failed` because the role cannot write them. `PutSecretValue` creates the first
version of an empty secret
([PutSecretValue](https://docs.aws.amazon.com/secretsmanager/latest/apireference/API_PutSecretValue.html)).
The policy names secret ARNs (with their random six-character suffix) from `Ref`, not a wildcard.

The image copy has two more roles, created unless `ServerImageUri` is set and `RunnerImageBuild`
is `false` (a unit test pins them too):

| Role | Statement | Actions | Resource |
|---|---|---|---|
| CodeBuild | Logs | `logs:CreateLogStream`, `logs:PutLogEvents` | the build's log group |
| CodeBuild | RegistryLogin | `ecr:GetAuthorizationToken` | `*` (the action has no resource-level permissions) |
| CodeBuild | PushImages | `ecr:BatchCheckLayerAvailability`, `BatchGetImage`, `CompleteLayerUpload`, `GetDownloadUrlForLayer`, `InitiateLayerUpload`, `PutImage`, `UploadLayerPart` | the stack's server and builder repositories (those that exist) |
| Custom resource | Logs | `logs:CreateLogStream`, `logs:PutLogEvents` | its log group |
| Custom resource | RunBuild | `codebuild:StartBuild`, `BatchGetBuilds`, `StopBuild` | the image copy project |
| Custom resource | ReadDigest | `ecr:DescribeImages` | the stack's server and builder repositories |
| Custom resource | StartRunnerImageBuild | `codebuild:StartBuild` | `project/<stack>-runner-images` (with `RunnerImageBuild`) |

The runner image build role (with `RunnerImageBuild`) follows the Packer amazon-ebs minimal policy,
minus what this build never uses (volume attach, `CopyImage`, `RegisterImage`, `GetPasswordData`,
snapshot sharing), and scopes every mutating EC2 action by the tag `spotlane-builder=installer`
that `run.sh` passes to Packer (`run_tags`, AMI and snapshot tags):

| Statement | Actions | Resource / condition |
|---|---|---|
| Logs | `logs:CreateLogStream`, `logs:PutLogEvents` | the build's log group |
| RegistryLogin / PullBuilderImage | `ecr:GetAuthorizationToken` / `BatchCheckLayerAvailability`, `BatchGetImage`, `GetDownloadUrlForLayer` | `*` / the builder repository |
| Discover | `ec2:Describe*` actions Packer calls (images, image attribute, instances, instance status, instance types and offerings, key pairs, Regions, security groups, snapshots, subnets, tags, volumes, VPCs) | `*` (no resource-level permissions) |
| LaunchTaggedBuildInstance | `ec2:RunInstances` | instance, volume, network interface with `aws:RequestTag/spotlane-builder = installer` |
| LaunchSupportingResources | `ec2:RunInstances` | images, subnets, security groups, key pairs in this Region |
| CreateTemporaryAccess | `ec2:CreateKeyPair`, `CreateSecurityGroup` | key pairs, security groups with the request tag |
| CreateSecurityGroupInVpc | `ec2:CreateSecurityGroup` | the stack's VPC; any VPC in the account with `RunnerImageBuildSubnetId` |
| TagOnCreate | `ec2:CreateTags` | only with `ec2:CreateAction` = `RunInstances`, `CreateKeyPair`, `CreateSecurityGroup` or `CreateImage` and the request tag |
| ReadWindowsBuildPassword (only with `RunnerImageBuildWindows`) | `ec2:GetPasswordData` | instances tagged `spotlane-builder=installer` |
| TagBuiltImages | `ec2:CreateTags` | AMIs and snapshots already tagged `spotlane-builder=installer` |
| ManageTemporaryAccess | `ec2:AuthorizeSecurityGroupIngress`, `DeleteSecurityGroup`, `DeleteKeyPair` | tagged security groups and key pairs |
| ManageBuildInstance | `ec2:StopInstances`, `TerminateInstances`, `ModifyInstanceAttribute`, `CreateImage` | tagged instances |
| CleanupBuildVolumes | `ec2:DeleteVolume` | tagged volumes |
| CreateTaggedImage | `ec2:CreateImage` | AMIs and snapshots with the request tag |
| ManageBuiltImages | `ec2:ModifyImageAttribute`, `DeregisterImage`, `DeleteSnapshot` | tagged AMIs and snapshots |
| PublishImageParameters | `ssm:PutParameter`, `ssm:GetParameter` | `parameter<RunnerImageParameterPrefix>images/*` |

The control plane resolves those parameters with its existing `ResolveRunnerImageParameters` grant
(`parameter<RunnerImageParameterPrefix>*`). The weekly schedule's role can only
`codebuild:StartBuild` the runner image project. No `iam:PassRole`: the build VM has no instance
profile.

No `iam:CreateServiceLinkedRole`, no write access to anything outside the stack, no KMS (SSE-S3,
SSE-SQS and the `aws/secretsmanager` key need no extra grants). If EBS encryption by default uses a
customer managed key, grant the Spot service-linked role and the control plane role access to it.

## Cost

Prices: US East (N. Virginia) list prices from the pages below, December 2026. Some pricing tables
did not render for automated reading; values marked * come from the page's worked examples or were
not machine-verifiable and should be checked on the page.

| Service | Price | Source |
|---|---|---|
| Lambda | $0.20 / 1M requests; arm64 $0.0000133334 / GB-s*; free tier 1M requests + 400,000 GB-s / month | https://aws.amazon.com/lambda/pricing/ |
| SQS | first 1M requests / month free; standard $0.40 / 1M* ; each 64 KB chunk = 1 request | https://aws.amazon.com/sqs/pricing/ |
| EventBridge Scheduler | 14M invocations / month free, then $1.00 / 1M | https://aws.amazon.com/eventbridge/pricing/ |
| DynamoDB on-demand | $0.625 / 1M WRU*, $0.125 / 1M RRU*, 25 GB storage free | https://aws.amazon.com/dynamodb/pricing/on-demand/ |
| Secrets Manager | $0.40 / secret / month, $0.05 / 10,000 API calls | https://aws.amazon.com/secrets-manager/pricing/ |
| S3 Standard | GET $0.0004 / 1,000; PUT ~$0.005 / 1,000*; storage ~$0.023 / GB-month* | https://aws.amazon.com/s3/pricing/ |
| Public IPv4 | $0.005 / hour per in-use address, no free tier | https://aws.amazon.com/vpc/pricing/ |
| EBS gp3 | ~$0.08 / GB-month*, billed per second (60 s minimum) | https://aws.amazon.com/ebs/pricing/ |
| SSM Parameter Store | Standard parameters, no charge*; `server.yaml` over 4 KB becomes an advanced parameter, $0.05 per month | https://aws.amazon.com/systems-manager/pricing/ |
| CodeBuild | `general1.small` $0.005 / build minute* (from the page's example), rounded up to the minute; 100 build minutes / month free (`general1.small` or `arm1.small`, does not expire) | https://aws.amazon.com/codebuild/pricing/ |
| ECR | $0.10 / GB-month private storage*; data transfer in and same-Region transfer to Lambda free | https://aws.amazon.com/ecr/pricing/ |

**Idle (no jobs), per month:**

| Item | Volume | Cost |
|---|---|---|
| Secrets Manager | 6 secrets (4 generated + 2 CI); 7 with a confidential OIDC client | **$2.40** ($2.80) |
| Scheduler ticks | 43,200 | $0 (free tier) |
| Lambda tick invocations | 43,200 × ~0.3 s × 0.5 GB ≈ 6,500 GB-s | $0 within free tier (≈ $0.09 + $0.01 without) |
| SQS polling by the event source | Lambda long-polls the queue continuously; polls are billed SQS requests ([launch post](https://aws.amazon.com/blogs/aws/aws-lambda-adds-amazon-simple-queue-service-to-supported-event-sources)). Assuming 5 pollers × 20 s long polls ≈ 650,000 requests | $0 within the 1M free requests (≈ $0.26 without) |
| DynamoDB (tick queries), S3, logs | a few cents | < $0.10 |
| ECR storage | up to 5 server images; at an assumed ~50 MB each ≈ 0.25 GB | ≈ $0.03 |
| **Total** | | **≈ $2.50 / month**, dominated by Secrets Manager |

Authentication adds 2 secrets ($0.80 / month), 3 with a confidential OIDC client ($1.20). Auth
secrets are read lazily: the admin token at most once a minute and session keys every 5 minutes per
warm instance, only while UI or API requests arrive; that is a few cents at $0.05 per 10,000 calls.

Each metrics or alert secret adds $0.40 / month, and the headers are read about every 5 minutes.

**Per upgrade** (new `ServerSourceImage`): one CodeBuild run of about 1 to 2 minutes (provisioning,
crane download, copy) ≈ $0.01, free within the 100 monthly free build minutes, plus a few seconds of
the 128 MB custom resource function. Re-deploying the same image runs no build.

**Runner image builds** (both images built in parallel; estimates*, check the pages above and
[EC2 On-Demand pricing](https://aws.amazon.com/ec2/pricing/on-demand/)):

| Item | Per build | Per month (weekly, about 4.3 builds) |
|---|---|---|
| CodeBuild `general1.small`, ~45 min wall time | ≈ $0.23 | ≈ $1.00 (the first 100 minutes each month are free) |
| Build VMs `c7i.large` + `c7g.large` on demand, ~30 min each | ≈ $0.08 | ≈ $0.35 |
| Public IPv4 and 10 GiB gp3 of the build VMs | < $0.01 | < $0.05 |
| AMI snapshots: 2 images × `RunnerImageKeep` (3) AMIs × ~5 GB at ~$0.05 / GB-month | | ≈ $1.50 |
| ECR: up to 3 builder images (~1 GB each with Packer, plugins and the Azure CLI) | | ≈ $0.30 |
| **Total** | | **≈ $3 / month** |

Each upgrade adds one build (≈ $0.30). `RunnerImageKeep=1` roughly halves the snapshot storage but
leaves no older AMI to fall back to.

**Per 1,000 jobs** (10-minute jobs, `m7g.large`-class spot VM, 30 GB root volume), control plane
plus per-VM overheads, excluding the VM's own hourly price (pass-through EC2 spot price):

| Item | Assumption per job | Per 1,000 jobs |
|---|---|---|
| Lambda requests | ~40 (3 webhooks, bootstrap, 2 events, 20 heartbeats, 10 telemetry, ~4 queue messages) | 40,000 → $0.008 |
| Lambda duration | 40 × 0.1 s × 0.5 GB = 2 GB-s | 2,000 GB-s → $0.03 |
| DynamoDB | ~30 writes, ~60 reads | $0.02 + $0.01 |
| S3 | ~10 telemetry PUTs + bootstrap put/get/delete | ~$0.06 |
| SQS | ~10 requests | $0.004 |
| Public IPv4 | 10 min | 167 h → **$0.83** |
| EBS gp3 30 GB | 10 min | ~$0.55 |
| **Total overhead** | | **≈ $1.50 per 1,000 jobs** (+ the EC2 instance-hours) |

The control plane itself is about $0.13 per 1,000 jobs; the public IPv4 address and root volume
of each runner dominate. Using existing subnets with a NAT gateway removes the IPv4 charge but a NAT
gateway costs far more at low volume, so the template creates one only
with `CreatePrivateSubnets=true`.

## Jobs without a public IP (`private=true`)

A job labelled `private=true` launches only in the subnets under `privateSubnets` in `server.yaml`,
with `AssociatePublicIpAddress=false` set on its network interface. Other jobs never use those subnets.
With no private subnets configured, such a job is not placed on AWS; if no other cloud can take it
either, it fails with a message that names this setting. It never falls back to a public IP.

- Created VPC: `CreatePrivateSubnets=true` adds one `/20` private subnet per AZ and a single public NAT
  gateway in the first AZ. The gateway bills per hour even when idle, plus per GB processed, and traffic
  from the other AZs also pays cross-AZ transfer. If that AZ fails, private jobs lose egress; for one
  gateway per AZ, bring your own subnets.
- Existing network: list your private subnets in `ExistingPrivateSubnetMap`. The template cannot check
  that they route to a [NAT gateway](https://docs.aws.amazon.com/vpc/latest/userguide/vpc-nat-gateway.html).

## Upgrade and rollback

- **New server version:** update the stack with the new release's `template.yaml` (its
  `ServerSourceImage` default is the new digest), or keep your template and pass
  `ServerSourceImage=ghcr.io/spotlane/spotlane-server@sha256:<new digest>`. CloudFormation updates
  `Custom::ServerImageCopy`, which copies the image (one CodeBuild run) and returns the new ECR
  digest; the function then gets the new `ImageUri` and CloudFormation updates its code in place.
  Messages and jobs are in DynamoDB/SQS, so nothing is lost. If the copy fails, the update fails
  before the function changes and rolls back.
- **Rollback:** update the stack again with the previous `ServerSourceImage`. If its copy is still in
  the repository (the last 5 are kept), no build runs; otherwise it is copied again. A failed stack
  update rolls back automatically to the previous template and parameters. Lambda periodically
  re-fetches the image, and a function whose image was deleted fails. The lifecycle policy expires
  the oldest copies once there are more than five, and a copy happens only for the image the
  function is about to run, so the running image is never the oldest of six. One exception: if the
  function runs the oldest of five copies (after a rollback) and an update copies a new image but
  then fails and rolls back, the running image can expire within a day. Fix the failed update and
  deploy again; the next successful update moves the function to a fresh copy.
- **With `ServerImageUri`:** push the new image to your ECR, then update the stack with the new
  `ServerImageUri` digest. Keep at least the last two images in that repository.
- **Switching** from `ServerImageUri` to the copy (clear `ServerImageUri`) creates the repository and
  copies the image; the other way deletes the stack's repository after the function moved to the
  override image.
- **Template upgrades** that change the table's key schema would replace the table; the
  `DeletionPolicy: Retain` keeps the old one, but the server would start empty. Adding or removing
  one global secondary index per stack update is done in place (more than one in the same update
  fails). The table definition is pinned to the server's `CreateTableInput` by
  `scripts/check-against-server.sh`.
- **Upgrading to a template that adds `byJobHistory`** (job history for triage): CloudFormation
  starts the index build and continues without waiting; DynamoDB backfills existing items, and the
  index cannot be queried until it is `ACTIVE`. Update in two steps: first the new
  `template.yaml` with your current `ServerSourceImage`/`ServerImageUri`, wait until
  `aws dynamodb describe-table --table-name <table> --query "Table.GlobalSecondaryIndexes[?IndexName=='byJobHistory'].IndexStatus"`
  shows `ACTIVE`, then the new image. Otherwise the history endpoint fails and triage runs without
  history until the index is active. Jobs last written by an older server have no history key
  and are not in the index; history fills in with new runs, no backfill is needed.
- **Runner images on upgrade:** a new release pins a new `RunnerImageBuilderSourceImage`; the
  update copies it and starts a runner image build without waiting for it. Runners keep using the
  previous AMIs until the build overwrites the parameters. Rolling back the stack starts a build
  with the previous builder image.
- **Upgrading from a template without runner image builds:** `RunnerImageBuild` defaults to `true`,
  so the update starts building images; your explicit `RunnerImageArm64`/`RunnerImageX64` stay in
  use. Stacks with `ExistingSubnetMap` must add `RunnerImageBuildSubnetId` (a public subnet) or set
  `RunnerImageBuild=false`; a template rule rejects the update otherwise. To move to the built
  images, clear `RunnerImageArm64`/`RunnerImageX64` after the first build succeeded.
- Config-only changes (images, CI app ID, subnets, `Oidc*`, `Otlp*` and `Alerts*` parameters) rewrite the SSM parameter and change
  `SPOTLANE_CONFIG_REVISION`, which makes Lambda start fresh execution environments. CloudFormation
  updates the function before the parameter, because the config contains the Function URL, and the
  server reads the parameter only when it starts. An environment that starts between the two
  therefore keeps the old configuration, and the tick, once a minute, keeps it in use until Lambda
  recycles it, which happens
  [every few hours](https://docs.aws.amazon.com/lambda/latest/dg/lambda-runtime-environment.html).
  You notice it when the stack update has finished but the Settings page still shows the old state
  (for example, metrics or an alert destination still off). To force fresh environments, change the
  function's timeout and put it back, after the stack update has finished:

  ```sh
  fn=<stack>-server
  aws lambda update-function-configuration --function-name "$fn" --timeout 59 --query LastUpdateStatus &&
    aws lambda wait function-updated-v2 --function-name "$fn" &&
    aws lambda update-function-configuration --function-name "$fn" --timeout 60 --query LastUpdateStatus &&
    aws lambda wait function-updated-v2 --function-name "$fn"
  ```

  [Every configuration change](https://aws.amazon.com/blogs/compute/operating-lambda-performance-optimization-part-1/)
  replaces the running environments. The function ends with the template's timeout of 60 seconds, so
  the stack does not drift; if the command stops halfway, run it again.

## Several installs in one account

Every runner machine carries `spotlane-install`, a hash of the control plane URL. The tick reaps a
machine it has no record of only when that tag is its own, so installs that share an account and
region leave each other's machines alone. Limits:

- **Upgrade every install that shares the scope.** A server older than this tag still reaps every
  `spotlane-managed` machine it does not know, whoever launched it.
- **Machines launched before the upgrade** have no install tag. Those in this install's records are
  finished and reaped as usual. The rest may belong to another install, so they are never deleted:
  the tick logs a warning with their IDs and counts them as `unclaimed` in its report. Once no
  install runs an older server and the jobs of that time are over, delete what is still listed:

  ```sh
  aws ec2 describe-instances --region REGION \
    --filters Name=tag-key,Values=spotlane-managed Name=instance-state-name,Values=pending,running,stopping,stopped \
    --query 'Reservations[].Instances[?!not_null(Tags[?Key==`spotlane-install`].Value | [0])].[InstanceId,LaunchTime]' --output text
  ```

- **Changing the control plane URL** changes the tag. Recorded machines are still reaped, but a
  machine whose launch was never recorded counts as another install's (`foreign` in the tick
  report) and stays. Let running jobs finish before the change, then look for leftovers with the
  old tag value. Never give two running installs the same URL.
- The tag separates the machines, not the permissions: the IAM policy of each install allows
  terminating any instance tagged `spotlane-managed=true`.

## Teardown

1. Stop new jobs (remove the CI webhook or uninstall the app) and wait for running jobs to finish.
2. Terminate leftover runners: `aws ec2 describe-instances --filters Name=tag-key,Values=spotlane-managed ...`
   and terminate them (the tick does this while the stack exists). If another install shares the account
   and region, filter on this install's `spotlane-install` value too.
3. `aws cloudformation delete-stack --stack-name spotlane`.

| Deleted | Retained (delete manually if unwanted) |
|---|---|
| Lambda functions, Function URL, permissions, event source mapping, schedules, queues (and their messages), SSM parameter, log groups, IAM roles, VPC/subnets/IGW/SG, all secrets, the image copy and runner image build projects, the stack's ECR repositories and their images | DynamoDB table (job history), S3 buckets (telemetry and cache; must be emptied before they can be deleted; also kept when `ObjectStorageCache` is turned off), `AWSServiceRoleForEC2Spot` if created here, images in a `ServerImageUri` repository, AMIs and their snapshots (built ones are tagged `spotlane-builder=installer`), the parameters under `<RunnerImageParameterPrefix>images/` |

Wait for a running runner image build to finish (or stop it) before deleting the stack: deleting
the VPC fails while a build VM is still in it, and a build that loses its role midway can leave the
temporary instance, key pair and security group (all tagged `spotlane-builder=installer`) behind.
To remove built images: `aws ec2 describe-images --owners self --filters Name=tag:spotlane-builder,Values=installer`,
then `deregister-image` and `delete-snapshot` for each, and
`aws ssm delete-parameters --names /spotlane/images/ubuntu24-full-arm64 /spotlane/images/ubuntu24-full-x64`.

The secrets have fixed names (`<stack>/...`). If Secrets Manager keeps a deleted secret in its
recovery window, re-creating a stack with the same name fails until the secret is restored or
force-deleted (`aws secretsmanager delete-secret --secret-id <name> --force-delete-without-recovery`).
The CloudFormation reference does not document which recovery window stack deletion uses.

## Security notes

- The Function URL is public by design (webhooks and agents). Every route authenticates itself:
  CI webhooks by provider signature, agent calls by one-job token plus the EC2 instance identity
  document, internal calls by the LWA pass-through check (and HMAC for queue messages). Lambda
  `InvokeFunction` is public only via the URL (`lambda:InvokedViaFunctionUrl`).
- Anyone can invoke the URL and run up Lambda requests; consider an account-level concurrency
  alarm. Reserved concurrency is not set because new accounts may not have enough unreserved
  concurrency.
- `/api/v1` and the web UI require a session or the admin token. OIDC sign-in uses PKCE, `state`
  and `nonce` and is restricted by the allow lists; see `internal/auth` in `spotlane-server`.
  Every Function URL instance keeps its own admin-token rate-limit counters, so the token's entropy
  is the real defence; rotate it after use.
- Generated keys never appear in the template, parameters or outputs. CI secrets are entered
  directly into Secrets Manager, never as stack parameters.
- Runner VMs: IMDSv2 required (set by the server at launch), no inbound rules, an IAM role with no
  permissions. Jobs on the VMs are untrusted CI code; keep the runner role empty unless needed.
- The control plane can only terminate, stop and start instances tagged `spotlane-managed=true` and can only
  launch instances that carry that tag. Anyone who can tag your instances with it and with this install's
  `spotlane-install` value can get them reaped; restrict `ec2:CreateTags` for those keys in other
  policies if that matters.
- S3 and SQS deny non-TLS access; the bucket blocks all public access and disables ACLs.

## Validation

```sh
python3 -m venv "$TMPDIR/cfn" && "$TMPDIR/cfn/bin/pip" install cfn-lint==1.61.0
"$TMPDIR/cfn/bin/cfn-lint" --regions us-east-1 eu-west-1 ap-south-1 us-west-1 -- deploy/aws/template.yaml
go test ./deploy/aws/
deploy/aws/scripts/check-against-server.sh
```

- `template_test.go` (public module, no private imports) parses the template, evaluates the
  intrinsic functions with fake values, and checks: the table equals
  `testdata/create-table-input.json`; `server.yaml` renders for each CI provider and network mode,
  decodes with unknown fields rejected and stays under the free 4 KB; secret names match the server's; the
  IAM action list; `WriteSecrets` names exactly session keys plus the enabled provider's secrets;
  the OIDC template rules; the session-key generator yields base64 of at least 32 bytes; the tick payload is a pass-through event; queue settings.
- `observability_test.go` checks that metrics and alerts are absent by default, the exact config and
  secrets of each feature, the rules and parameter patterns, and that the longest accepted values
  still fit an advanced SSM parameter (8 KB) and Lambda's 4 KB of environment variables, with
  realistic resource names and an OIDC configuration.
- `image_copy_test.go` checks the image source rule and parameter patterns, that copy mode creates
  the repository, build and custom resource and points the function at `<repository>@<copied digest>`
  while override mode creates none of them, the repository settings, the pinned and
  checksum-verified `crane` download, the timeouts (build + queue fit in the function, which fits in
  `ServiceTimeout`), the inline code (no comments, no `cfnresponse`), and the two image copy roles.
- `runner_images_test.go` checks the runner image rules (build disabled needs `RunnerImageArm64`,
  build enabled needs the builder image and, with existing subnets, a build subnet), parameter
  patterns and the pin-friendly layout of `RunnerImageBuilderSourceImage`, which resources exist with
  the build on, off and without a schedule, the default SSM names in `server.yaml` and that explicit
  values win, the build environment contract of `images/builder/run.sh`, that the parameter path is
  covered by both the build role and the control plane's `ResolveRunnerImageParameters` grant, the
  build role's actions and `spotlane-builder=installer` conditions, the schedule's templated
  CodeBuild target and role, the trigger wiring (Delete answers success first, no waiting), the
  builder image copy and the outputs.
- `scripts/check-against-server.sh` needs a `spotlane-server` checkout next to this repo (or
  `SPOTLANE_SERVER_DIR`). Without writing to it, it uses `go test -overlay` to dump
  `CreateTableInput` plus the `TimeToLiveInput` specification as JSON and to run `app.LoadConfig` on every rendered config, then diffs the
  dump against `testdata/create-table-input.json` (`-update` rewrites it).

## References

- Lambda Web Adapter: https://github.com/awslabs/aws-lambda-web-adapter (v1.1.0, `src/lib.rs`)
- lambda_http pass-through: https://github.com/awslabs/aws-lambda-rust-runtime/tree/main/lambda-http/src
- Lambda environment variable limit: https://docs.aws.amazon.com/lambda/latest/dg/configuration-envvars.html
- Lambda internet access: https://docs.aws.amazon.com/lambda/latest/dg/configuration-vpc-internet.html
- SSM parameter tiers: https://docs.aws.amazon.com/systems-manager/latest/userguide/parameter-store-advanced-parameters.html
- Function URL auth: https://docs.aws.amazon.com/lambda/latest/dg/urls-auth.html
- Container images for Lambda: https://docs.aws.amazon.com/lambda/latest/dg/images-create.html
- ECR pull through cache (no Lambda support): https://docs.aws.amazon.com/AmazonECR/latest/userguide/pull-through-cache.html
- ECR repository (CloudFormation, `EmptyOnDelete`): https://docs.aws.amazon.com/AWSCloudFormation/latest/TemplateReference/aws-resource-ecr-repository.html
- Custom resource `ServiceTimeout`: https://docs.aws.amazon.com/AWSCloudFormation/latest/TemplateReference/aws-resource-cloudformation-customresource.html
- cfn-response module: https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/cfn-lambda-function-code-cfnresponsemodule.html
- Lambda runtimes: https://docs.aws.amazon.com/lambda/latest/dg/lambda-runtimes.html
- CodeBuild compute types and Regions: https://docs.aws.amazon.com/codebuild/latest/userguide/build-env-ref-compute-types.html
- CodeBuild curated images: https://docs.aws.amazon.com/codebuild/latest/userguide/ec2-compute-images.html and https://github.com/aws/aws-codebuild-docker-images
- CodeBuild pricing: https://aws.amazon.com/codebuild/pricing/
- ECR pricing: https://aws.amazon.com/ecr/pricing/
- crane v0.22.1: https://github.com/google/go-containerregistry/releases/tag/v0.22.1
- SQS event source: https://docs.aws.amazon.com/lambda/latest/dg/services-sqs-configure.html
- Partial batch responses: https://docs.aws.amazon.com/lambda/latest/dg/services-sqs-errorhandling.html
- Scheduler templated targets: https://docs.aws.amazon.com/scheduler/latest/UserGuide/managing-targets-templated.html
- Packer amazon plugin (minimal IAM policy, amazon-ebs): https://developer.hashicorp.com/packer/integrations/hashicorp/amazon and https://github.com/hashicorp/packer-plugin-amazon/tree/v1.8.4/builder
- EC2 tag-on-create and `ec2:CreateAction`: https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/supported-iam-actions-tagging.html
- CloudFormation template size limits: https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/cloudformation-limits.html
- Scheduler context attributes: https://docs.aws.amazon.com/scheduler/latest/UserGuide/managing-schedule-context-attributes.html
- Spot service-linked role: https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/service-linked-roles-spot-instance-requests.html
- SSM parameters as AMI IDs: https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/using-systems-manager-parameter-to-find-AMI.html
- Quick-create links: https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/cfn-console-create-stacks-quick-create-links.html
- Secrets Manager secret (CloudFormation), `Ref` returns the ARN, empty secrets: https://docs.aws.amazon.com/AWSCloudFormation/latest/TemplateReference/aws-resource-secretsmanager-secret.html
- GenerateSecretString (`ExcludePunctuation`, `IncludeSpace`): https://docs.aws.amazon.com/AWSCloudFormation/latest/TemplateReference/aws-properties-secretsmanager-secret-generatesecretstring.html
- Template rules (`Fn::And`, `Fn::Not`, `Fn::Equals`): https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/rules-section-structure.html
- Secrets Manager actions and resource types: https://docs.aws.amazon.com/service-authorization/latest/reference/list_awssecretsmanager.html
- PutSecretValue: https://docs.aws.amazon.com/secretsmanager/latest/apireference/API_PutSecretValue.html
- Secrets Manager pricing: https://aws.amazon.com/secrets-manager/pricing/
