data "ruckus_zone" "hq" {
  name = "HQ"
}

resource "ruckus_wlan_group" "staff" {
  zone_id     = data.ruckus_zone.hq.id
  name        = "staff"
  description = "Staff WLANs"
}
