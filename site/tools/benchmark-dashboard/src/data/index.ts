// Centralized benchmark data manager
import {
  BenchmarkDataset,
  TestSuite,
  PerformanceComparison,
  LatencyComparison,
  ResourceComparison
} from './types';
import { benchmarkData as v171TestSuite } from './versions/v1.7.1';
import { benchmarkData as v170TestSuite } from './versions/v1.7.0';
import { benchmarkData as v165TestSuite } from './versions/v1.6.5';
import { benchmarkData as v164TestSuite } from './versions/v1.6.4';
import { benchmarkData as v161TestSuite } from './versions/v1.6.1';
import { benchmarkData as v160TestSuite } from './versions/v1.6.0';
import { benchmarkData as v155TestSuite } from './versions/v1.5.5';
import { benchmarkData as v154TestSuite } from './versions/v1.5.4';
import { benchmarkData as v153TestSuite } from './versions/v1.5.3';
import { benchmarkData as v152TestSuite } from './versions/v1.5.2';
import { benchmarkData as v150TestSuite } from './versions/v1.5.0';
import { benchmarkData as v145TestSuite } from './versions/v1.4.5';
import { benchmarkData as v144TestSuite } from './versions/v1.4.4';
import { benchmarkData as v143TestSuite } from './versions/v1.4.3';
import { benchmarkData as v142TestSuite } from './versions/v1.4.2';
import { benchmarkData as v141TestSuite } from './versions/v1.4.1';
import { benchmarkData as v140TestSuite } from './versions/v1.4.0';
import { benchmarkData as v133TestSuite } from './versions/v1.3.3';
import { benchmarkData as v132TestSuite } from './versions/v1.3.2';
import { benchmarkData as v131TestSuite } from './versions/v1.3.1';
import { benchmarkData as v130TestSuite } from './versions/v1.3.0';
import { benchmarkData as v128TestSuite } from './versions/v1.2.8';
import { benchmarkData as v127TestSuite } from './versions/v1.2.7';
import { benchmarkData as v126TestSuite } from './versions/v1.2.6';
import { benchmarkData as v125TestSuite } from './versions/v1.2.5';
import { benchmarkData as v124TestSuite } from './versions/v1.2.4';
import { benchmarkData as v123TestSuite } from './versions/v1.2.3';
import { benchmarkData as v122TestSuite } from './versions/v1.2.2';
import { benchmarkData as v121TestSuite } from './versions/v1.2.1';
import { benchmarkData as v120TestSuite } from './versions/v1.2.0';
import { benchmarkData as v114TestSuite } from './versions/v1.1.4';
import { benchmarkData as v113TestSuite } from './versions/v1.1.3';
import { benchmarkData as v112TestSuite } from './versions/v1.1.2';
import { benchmarkData as v111TestSuite } from './versions/v1.1.1';
import { benchmarkData as v110TestSuite } from './versions/v1.1.0';

import { benchmarkData as v166TestSuite } from './versions/v1.6.6';

import { benchmarkData as v172TestSuite } from './versions/v1.7.2';

import { benchmarkData as v167TestSuite } from './versions/v1.6.7';

import { benchmarkData as v173TestSuite } from './versions/v1.7.3';

import { benchmarkData as v180TestSuite } from './versions/v1.8.0';

import { benchmarkData as v181TestSuite } from './versions/v1.8.1';

import { benchmarkData as v174TestSuite } from './versions/v1.7.4';

import { benchmarkData as v182TestSuite } from './versions/v1.8.2';

import { benchmarkData as v175TestSuite } from './versions/v1.7.5';

import { benchmarkData as v183TestSuite } from './versions/v1.8.3';

import { benchmarkData as v184TestSuite } from './versions/v1.8.4';

import { benchmarkData as v185TestSuite } from './versions/v1.8.5';

import { benchmarkData as v186TestSuite } from './versions/v1.8.6';

import { benchmarkData as v190TestSuite } from './versions/v1.9.0';

import { benchmarkData as v191TestSuite } from './versions/v1.9.1';

import { benchmarkData as v192TestSuite } from './versions/v1.9.2';

import { benchmarkData as v193TestSuite } from './versions/v1.9.3';

import { benchmarkData as v1100TestSuite } from './versions/v1.10.0';

import { benchmarkData as v194TestSuite } from './versions/v1.9.4';

import { benchmarkData as v1101TestSuite } from './versions/v1.10.1';

import { benchmarkData as v195TestSuite } from './versions/v1.9.5';

// Import all version data
// NOTE: the line above is an anchor used by tools/src/benchmark-dashboard-sync;
// keep it unchanged. The list is sorted by version below, newest first, so new
// releases can be added in any order.
export const allTestSuites: TestSuite[] = [
  v195TestSuite,
  v1101TestSuite,
  v1100TestSuite,
  v194TestSuite,
  v193TestSuite,
  v192TestSuite,
  v191TestSuite,
  v190TestSuite,
  v186TestSuite,
  v185TestSuite,
  v184TestSuite,
  v183TestSuite,
  v182TestSuite,
  v181TestSuite,
  v180TestSuite,
  v175TestSuite,
  v174TestSuite,
  v173TestSuite,
  v172TestSuite,
  v171TestSuite,
  v170TestSuite,
  v167TestSuite,
  v166TestSuite,
  v165TestSuite,
  v164TestSuite,
  v161TestSuite,
  v160TestSuite,
  v155TestSuite,
  v154TestSuite,
  v153TestSuite,
  v152TestSuite,
  v150TestSuite,
  v145TestSuite,
  v144TestSuite,
  v143TestSuite,
  v142TestSuite,
  v141TestSuite,
  v140TestSuite,
  v133TestSuite,
  v132TestSuite,
  v131TestSuite,
  v130TestSuite,
  v128TestSuite,
  v127TestSuite,
  v126TestSuite,
  v125TestSuite,
  v124TestSuite,
  v123TestSuite,
  v122TestSuite,
  v121TestSuite,
  v120TestSuite,
  v114TestSuite,
  v113TestSuite,
  v112TestSuite,
  v111TestSuite,
  v110TestSuite,
].sort((a, b) => compareVersionsDesc(a.metadata.version, b.metadata.version));

// Compare two "major.minor.patch" versions numerically, newest first. A function
// declaration so it is hoisted above its use in allTestSuites.
function compareVersionsDesc(a: string, b: string): number {
  const pa = a.split('.').map(Number);
  const pb = b.split('.').map(Number);
  for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
    const diff = (pb[i] || 0) - (pa[i] || 0);
    if (diff !== 0) {
      return diff;
    }
  }
  return 0;
}

// Complete dataset
export const benchmarkDataset: BenchmarkDataset = {
  testSuites: allTestSuites
};

// ========================================
// DATA PROCESSING UTILITIES
// ========================================

// Get all available versions
export const getAvailableVersions = (): string[] => {
  return allTestSuites.map(suite => suite.metadata.version);
};

// Get all available run IDs
export const getAvailableRunIds = (): string[] => {
  return allTestSuites.map(suite => suite.metadata.runId);
};

// Filter data by version(s)
export const getDataByVersions = (versions: string[]): TestSuite[] => {
  return allTestSuites.filter(suite => versions.includes(suite.metadata.version));
};

// Filter data by date range
export const getDataByDateRange = (startDate: string, endDate: string): TestSuite[] => {
  return allTestSuites.filter(suite => {
    const suiteDate = new Date(suite.metadata.date);
    return suiteDate >= new Date(startDate) && suiteDate <= new Date(endDate);
  });
};

// Get latest data for each version
export const getLatestDataPerVersion = (): TestSuite[] => {
  const versionMap = new Map<string, TestSuite>();

  allTestSuites.forEach(suite => {
    const existing = versionMap.get(suite.metadata.version);
    if (!existing || new Date(suite.metadata.date) > new Date(existing.metadata.date)) {
      versionMap.set(suite.metadata.version, suite);
    }
  });

  return Array.from(versionMap.values());
};

// ========================================
// COMPARISON DATA GENERATORS
// ========================================

// Generate performance comparison data across versions
export const generatePerformanceComparison = (versions?: string[]): PerformanceComparison[] => {
  const suitesToProcess = versions ? getDataByVersions(versions) : allTestSuites;

  return suitesToProcess.flatMap(suite =>
    suite.results.map(result => ({
      version: suite.metadata.version,
      runId: suite.metadata.runId,
      date: suite.metadata.date,
      routes: result.routes,
      phase: result.phase,
      throughput: result.throughput,
      meanLatency: result.latency.mean,
      p95Latency: result.latency.percentiles.p95,
      totalMemory: result.resources.envoyGateway.memory.mean + result.resources.envoyProxy.memory.mean,
      totalCpu: result.resources.envoyGateway.cpu.mean + result.resources.envoyProxy.cpu.mean
    }))
  );
};

// Generate latency comparison data across versions
export const generateLatencyComparison = (versions?: string[]): LatencyComparison[] => {
  const suitesToProcess = versions ? getDataByVersions(versions) : allTestSuites;

  return suitesToProcess.flatMap(suite =>
    suite.results.map(result => ({
      version: suite.metadata.version,
      runId: suite.metadata.runId,
      routes: result.routes,
      phase: result.phase,
      p50: result.latency.percentiles.p50,
      p75: result.latency.percentiles.p75,
      p90: result.latency.percentiles.p90,
      p95: result.latency.percentiles.p95,
      p99: result.latency.percentiles.p99,
      p999: result.latency.percentiles.p999
    }))
  );
};

// Generate resource comparison data across versions
export const generateResourceComparison = (versions?: string[]): ResourceComparison[] => {
  const suitesToProcess = versions ? getDataByVersions(versions) : allTestSuites;

  return suitesToProcess.flatMap(suite =>
    suite.results.map(result => ({
      version: suite.metadata.version,
      runId: suite.metadata.runId,
      routes: result.routes,
      phase: result.phase,
      envoyGatewayMemory: result.resources.envoyGateway.memory.mean,
      envoyGatewayCpu: result.resources.envoyGateway.cpu.mean,
      envoyProxyMemory: result.resources.envoyProxy.memory.mean,
      envoyProxyCpu: result.resources.envoyProxy.cpu.mean
    }))
  );
};

// ========================================
// BACKWARD COMPATIBILITY
// ========================================
// Export data in the old format for existing components

// Get the latest v1.4.1 data for backward compatibility
const currentV141Suite = allTestSuites.find(suite => suite.metadata.version === '1.4.1');

export const benchmarkResults = currentV141Suite?.results || [];
export const testConfiguration = currentV141Suite?.metadata.testConfiguration || {
  rps: 10000,
  connections: 100,
  duration: 30,
  cpuLimit: '1000m',
  memoryLimit: '2000Mi'
};

// Generate backward-compatible processed data
export const performanceSummary = {
  totalTests: benchmarkResults.length,
  scaleUpTests: benchmarkResults.filter(r => r.phase === 'scaling-up').length,
  scaleDownTests: benchmarkResults.filter(r => r.phase === 'scaling-down').length,
  maxRoutes: benchmarkResults.length > 0 ? Math.max(...benchmarkResults.map(r => r.routes)) : 0,
  minRoutes: benchmarkResults.length > 0 ? Math.min(...benchmarkResults.map(r => r.routes)) : 0,
  avgThroughput: benchmarkResults.length > 0 ? benchmarkResults.reduce((sum, r) => sum + r.throughput, 0) / benchmarkResults.length : 0,
  avgLatency: benchmarkResults.length > 0 ? benchmarkResults.reduce((sum, r) => sum + r.latency.mean, 0) / benchmarkResults.length : 0
};

export const latencyPercentileComparison = benchmarkResults.map(result => ({
  routes: result.routes,
  phase: result.phase,
  p50: result.latency.percentiles.p50,
  p75: result.latency.percentiles.p75,
  p90: result.latency.percentiles.p90,
  p95: result.latency.percentiles.p95,
  p99: result.latency.percentiles.p99,
  p999: result.latency.percentiles.p999
}));

export const resourceTrends = benchmarkResults.map(result => ({
  routes: result.routes,
  phase: result.phase,
  envoyGatewayMemory: result.resources.envoyGateway.memory.mean,
  envoyGatewayCpu: result.resources.envoyGateway.cpu.mean,
  envoyProxyMemory: result.resources.envoyProxy.memory.mean,
  envoyProxyCpu: result.resources.envoyProxy.cpu.mean
}));

export const performanceMatrix = benchmarkResults.map(result => ({
  testName: result.testName,
  routes: result.routes,
  phase: result.phase,
  throughput: result.throughput,
  meanLatency: result.latency.mean,
  p95Latency: result.latency.percentiles.p95,
  totalMemory: result.resources.envoyGateway.memory.mean + result.resources.envoyProxy.memory.mean,
  totalCpu: result.resources.envoyGateway.cpu.mean + result.resources.envoyProxy.cpu.mean
}));
