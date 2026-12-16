build {
  name = "spotlane"

  sources = [
    "source.amazon-ebs.ubuntu",
    "source.googlecompute.ubuntu",
    "source.azure-arm.ubuntu",
  ]

  provisioner "shell" {
    execute_command = "chmod +x {{ .Path }}; sudo env {{ .Vars }} {{ .Path }}"
    env             = merge(local.provision_env, local.gpu_env, { SPOTLANE_CLOUD = lookup(local.cloud_by_source, source.type, "") })
    scripts         = ["${path.root}/../scripts/00-prepare.sh"]
  }

  provisioner "shell" {
    execute_command   = "chmod +x {{ .Path }}; sudo env {{ .Vars }} {{ .Path }}"
    inline            = ["if [ -f /var/run/reboot-required ]; then systemctl reboot; fi"]
    expect_disconnect = true
  }

  provisioner "file" {
    pause_before = "30s"
    source       = var.spotlane_binary
    destination  = "/tmp/spotlane"
  }

  provisioner "shell" {
    execute_command = "chmod +x {{ .Path }}; sudo env {{ .Vars }} {{ .Path }}"
    env             = merge(local.provision_env, local.gpu_env, { SPOTLANE_CLOUD = lookup(local.cloud_by_source, source.type, "") })
    scripts = [
      "${path.root}/../scripts/10-packages.sh",
      "${path.root}/../scripts/20-spotlane.sh",
      "${path.root}/../scripts/30-docker.sh",
      "${path.root}/../scripts/35-nvidia.sh",
      "${path.root}/../scripts/40-node.sh",
      "${path.root}/../scripts/50-ci-runners.sh",
      "${path.root}/../scripts/60-cloud.sh",
      "${path.root}/../scripts/90-cleanup.sh",
    ]
  }

  provisioner "shell" {
    only            = ["azure-arm.ubuntu"]
    execute_command = "chmod +x {{ .Path }}; {{ .Vars }} sudo -E sh '{{ .Path }}'"
    inline          = ["/usr/sbin/waagent -force -deprovision+user && export HISTSIZE=0 && sync"]
    inline_shebang  = "/bin/sh -x"
    skip_clean      = true
  }

  post-processor "manifest" {
    output     = var.manifest_path
    strip_path = true
    custom_data = {
      image                = local.image_name
      version              = local.version
      arch                 = var.arch
      ubuntu_release       = var.ubuntu_release
      gcp_project          = var.gcp_project_id
      azure_subscription   = var.azure_subscription_id
      azure_resource_group = var.azure_gallery_resource_group
      azure_gallery        = var.azure_gallery_name
      azure_image          = local.azure_image_def
      azure_image_version  = local.azure_image_version
    }
  }
}
