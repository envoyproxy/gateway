+++
title = "Welcome to Envoy Gateway"
linktitle = "Documentation"
description = "Envoy Gateway Documents"

[[cascade]]
type = "docs"
+++

Envoy Gateway is an open source project for managing [Envoy Proxy](https://www.envoyproxy.io/) as a standalone or Kubernetes-based application
gateway. [Gateway API](https://gateway-api.sigs.k8s.io/) resources are used to dynamically provision and configure the managed Envoy Proxies.

![architecture](/img/traffic.png)

## Project status

Envoy Gateway is a sub-project of [Envoy](https://www.envoyproxy.io/), a [graduated CNCF project](https://www.cncf.io/projects/envoy/). Where to find the details when you evaluate it:

- **Releases and support:** Envoy Gateway follows semantic versioning and ships a minor release every quarter. A minor release is supported for 6 months, and the maintainers may reassess that as the project matures. [Releases](/news/releases/) has the schedule and end-of-life dates.
- **What it runs with:** the [Compatibility Matrix](/news/releases/matrix/) lists the Envoy Proxy, Gateway API and Kubernetes versions each release is tested against.
- **Who uses it:** the organizations that have added themselves as adopters, and the companies that offer enterprise support, are shown on the [home page](/). The [Adopters](/community/adopters/) and [Enterprise Support](/community/enterprise_support/) pages explain how to be listed.
- **Coming from NGINX Ingress:** [Migrating from Ingress Resources](/latest/install/migrating-to-envoy/) describes `ingress2eg`, an unofficial proof-of-concept tool that converts NGINX annotations to Envoy Gateway resources.

## Ready to get started?

New to Envoy Gateway? Start with the [Quickstart guide](tasks/quickstart/) to install Envoy Gateway and route your first request. To understand how the pieces fit together first, read the [Concepts overview](concepts/).
