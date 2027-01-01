Fixed GRPCRoute custom backends (extension-server `backendResources`) not being handed to the extension server's route and cluster hooks, so the custom backend cluster was never configured.
