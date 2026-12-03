packer {
  required_version = ">= 1.11.0"

  required_plugins {
    amazon = {
      source  = "github.com/hashicorp/amazon"
      version = "= 1.8.4"
    }
    googlecompute = {
      source  = "github.com/hashicorp/googlecompute"
      version = "= 1.2.9"
    }
    azure = {
      source  = "github.com/hashicorp/azure"
      version = "= 2.6.5"
    }
  }
}
