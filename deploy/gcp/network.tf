resource "google_compute_network" "runners" {
  name                    = "${var.name}-runners"
  description             = "Spotlane runner VMs. No ingress firewall rules: the implied deny-ingress rule applies."
  auto_create_subnetworks = false
  routing_mode            = "REGIONAL"

  depends_on = [google_project_service.apis]
}

resource "google_compute_subnetwork" "runners" {
  for_each = var.runner_regions

  name                     = "${var.name}-runners-${each.key}"
  region                   = each.key
  network                  = google_compute_network.runners.id
  ip_cidr_range            = each.value
  private_ip_google_access = true
}
