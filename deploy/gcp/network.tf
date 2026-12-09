resource "google_compute_network" "runners" {
  count = local.shared_vpc ? 0 : 1

  name                    = "${var.name}-runners"
  description             = "Spotlane runner VMs. No ingress firewall rules: the implied deny-ingress rule applies."
  auto_create_subnetworks = false
  routing_mode            = "REGIONAL"

  depends_on = [google_project_service.apis]
}

resource "google_compute_subnetwork" "runners" {
  for_each = local.shared_vpc ? {} : var.runner_regions

  name                     = "${var.name}-runners-${each.key}"
  region                   = each.key
  network                  = google_compute_network.runners[0].id
  ip_cidr_range            = each.value
  private_ip_google_access = true
}

moved {
  from = google_compute_network.runners
  to   = google_compute_network.runners[0]
}

resource "google_compute_router" "runners" {
  for_each = var.runner_nat && !local.shared_vpc ? var.runner_regions : {}

  name    = "${var.name}-runners-${each.key}"
  region  = each.key
  network = google_compute_network.runners[0].id
}

resource "google_compute_router_nat" "runners" {
  for_each = google_compute_router.runners

  name                                = "${var.name}-runners-${each.key}"
  router                              = each.value.name
  region                              = each.key
  nat_ip_allocate_option              = local.nat_manual ? "MANUAL_ONLY" : "AUTO_ONLY"
  nat_ips                             = lookup(local.nat_address_ids, each.key, null)
  source_subnetwork_ip_ranges_to_nat  = "LIST_OF_SUBNETWORKS"
  enable_dynamic_port_allocation      = true
  enable_endpoint_independent_mapping = false
  min_ports_per_vm                    = 64
  max_ports_per_vm                    = 4096

  subnetwork {
    name                    = google_compute_subnetwork.runners[each.key].id
    source_ip_ranges_to_nat = ["ALL_IP_RANGES"]
  }

  log_config {
    enable = true
    filter = "ERRORS_ONLY"
  }
}

data "google_compute_address" "nat" {
  for_each = local.nat_addresses

  project = each.value.project
  region  = each.value.runner_region
  name    = each.value.name
}
