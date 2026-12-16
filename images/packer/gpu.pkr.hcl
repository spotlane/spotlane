variable "nvidia_driver_branch" {
  type        = string
  default     = "580"
  description = "NVIDIA driver branch of the GPU flavor; names the apt packages."
}

variable "nvidia_driver_version" {
  type        = string
  default     = "580.196.11"
  description = "Exact driver version, pinned with nvidia-driver-pinning-<version> from the NVIDIA apt repository."
}

variable "nvidia_container_toolkit_version" {
  type    = string
  default = "1.20.3-1"
}

variable "gpu_verify" {
  type        = bool
  default     = true
  description = "Fail the GPU build unless nvidia-smi sees a GPU on the build VM and inside a container. Turn off only to build on a VM without a GPU."
}

variable "gpu_verify_image" {
  type        = string
  default     = "ubuntu:24.04"
  description = "Container image the GPU check runs nvidia-smi in; removed afterwards."
}

variable "gpu_disk_size" {
  type        = number
  default     = 40
  description = "Root disk GB of the GPU flavor on AWS and GCP. GCP requires at least 40 GB on a VM with attached GPUs."
}

variable "aws_gpu_instance_type" {
  type    = string
  default = "g4dn.xlarge"
}

variable "gcp_gpu_machine_type" {
  type        = string
  default     = "n1-standard-4"
  description = "N1 machine type of the GPU build VM; gcp_gpu_accelerator is attached to it."
}

variable "gcp_gpu_accelerator" {
  type    = string
  default = "nvidia-tesla-t4"
}

variable "azure_gpu_vm_size" {
  type    = string
  default = "Standard_NC4as_T4_v3"
}

variable "azure_gpu_driver" {
  type        = string
  default     = "cuda"
  description = "cuda: driver from the NVIDIA apt repository, for NCasT4_v3, NC_A100_v4 and NCads_H100_v5. grid: the GRID driver Microsoft redistributes, for NCasT4_v3, NVadsA10_v5 and NCv6. Must match clouds.azure.gpuDriver of the server."
  validation {
    condition     = contains(["cuda", "grid"], var.azure_gpu_driver)
    error_message = "The azure_gpu_driver must be cuda or grid."
  }
}

variable "azure_grid_driver_url" {
  type    = string
  default = "https://download.microsoft.com/download/4efc1974-7b6f-431f-ab2d-b8d99bb8a512/NVIDIA-Linux-x86_64-580.178.04-grid-azure.run"
}

variable "azure_grid_driver_sha256" {
  type    = string
  default = "100dab7559cfa1cf896fac923681ba93fe75c1b5ac7102f9264396a2585d67af"
}

locals {
  gpu = var.flavor == "gpu"

  aws_build_instance_type = local.gpu ? var.aws_gpu_instance_type : lookup(var.aws_instance_type, var.arch, "")
  aws_root_size           = local.gpu ? max(var.gpu_disk_size, var.aws_volume_size) : var.aws_volume_size
  gcp_boot_size           = local.gpu ? max(var.gpu_disk_size, var.gcp_disk_size) : var.gcp_disk_size
  azure_build_vm_size     = local.gpu ? var.azure_gpu_vm_size : lookup(var.azure_vm_size, var.arch, "")

  gpu_env = {
    GPU_FLAVOR                       = "${local.gpu}"
    NVIDIA_DRIVER_BRANCH             = var.nvidia_driver_branch
    NVIDIA_DRIVER_VERSION            = var.nvidia_driver_version
    NVIDIA_CONTAINER_TOOLKIT_VERSION = var.nvidia_container_toolkit_version
    GPU_VERIFY                       = "${var.gpu_verify}"
    GPU_VERIFY_IMAGE                 = var.gpu_verify_image
    AZURE_GPU_DRIVER                 = var.azure_gpu_driver
    AZURE_GRID_DRIVER_URL            = var.azure_grid_driver_url
    AZURE_GRID_DRIVER_SHA256         = var.azure_grid_driver_sha256
  }
}
