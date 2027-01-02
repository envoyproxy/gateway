Fixed the Helm chart to place the disabled topology injector configuration under `provider.kubernetes`, so the controller honors `topologyInjector.enabled=false`.
