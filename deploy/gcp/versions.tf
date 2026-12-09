terraform {
  required_version = ">= 1.11.0"

  required_providers {
    google = {
      source  = "hashicorp/google"
      version = "8.12.0"
    }
    google-beta = {
      source  = "hashicorp/google-beta"
      version = "8.12.0"
    }
    random = {
      source  = "hashicorp/random"
      version = "3.9.1"
    }
  }
}

provider "google" {
  project               = var.project_id
  region                = var.region
  user_project_override = var.billing_project != null
  billing_project       = var.billing_project
}

provider "google-beta" {
  project               = var.project_id
  region                = var.region
  user_project_override = var.billing_project != null
  billing_project       = var.billing_project
}
