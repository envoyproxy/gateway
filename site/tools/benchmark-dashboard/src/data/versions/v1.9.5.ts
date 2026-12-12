import { TestSuite } from '../types';

// Benchmark data extracted from release artifact for version 1.9.5
// Generated from benchmark_result.json

export const benchmarkData: TestSuite = {
  "metadata": {
    "version": "1.9.5",
    "runId": "1.9.5-release-2026-12-10",
    "date": "2026-12-10T10:57:08Z",
    "environment": "GitHub Release",
    "description": "Benchmark results for version 1.9.5 from release artifacts",
    "downloadUrl": "https://github.com/envoyproxy/gateway/releases/download/v1.9.5/benchmark_report.zip",
    "testConfiguration": {
      "connections": 100,
      "cpuLimit": "1000m",
      "duration": 90,
      "memoryLimit": "2000Mi",
      "rps": 100
    }
  },
  "results": [
    {
      "testName": "scaling up httproutes to 10 with 2 routes per hostname at 100 rps",
      "routes": 10,
      "routesPerHostname": 2,
      "phase": "scaling-up",
      "throughput": 404.4943820224719,
      "totalRequests": 36000,
      "latency": {
        "max": 16.065535,
        "min": 0.358784,
        "mean": 0.493152,
        "pstdev": 0.256242,
        "percentiles": {
          "p50": 0.455071,
          "p75": 0.47751899999999997,
          "p80": 0.481871,
          "p90": 0.504127,
          "p95": 0.576607,
          "p99": 1.556543,
          "p999": 3.527807
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 131.51171875,
            "min": 110.71484375,
            "mean": 124.14973958333333
          },
          "cpu": {
            "max": 1.1333333333333333,
            "min": 0.3333333333333336,
            "mean": 0.5466666666666669
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 18.0234375,
            "min": 4.9140625,
            "mean": 15.796354166666667
          },
          "cpu": {
            "max": 9.790347003154572,
            "min": 5.5091914311251315,
            "mean": 8.034130496321147
          }
        }
      },
      "poolOverflow": 0,
      "upstreamConnections": 8,
      "counters": {
        "benchmark.http_2xx": {
          "value": 36000,
          "perSecond": 404.4943820224719
        },
        "cluster_manager.cluster_added": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "default.total_match_count": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "membership_change": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "runtime.load_success": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "runtime.override_dir_not_exists": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "upstream_cx_http1_total": {
          "value": 8,
          "perSecond": 0.0898876404494382
        },
        "upstream_cx_rx_bytes_total": {
          "value": 5652000,
          "perSecond": 63505.61797752809
        },
        "upstream_cx_total": {
          "value": 8,
          "perSecond": 0.0898876404494382
        },
        "upstream_cx_tx_bytes_total": {
          "value": 1620000,
          "perSecond": 18202.247191011236
        },
        "upstream_rq_pending_total": {
          "value": 8,
          "perSecond": 0.0898876404494382
        },
        "upstream_rq_total": {
          "value": 36000,
          "perSecond": 404.4943820224719
        }
      }
    },
    {
      "testName": "scaling up httproutes to 50 with 10 routes per hostname at 300 rps",
      "routes": 50,
      "routesPerHostname": 10,
      "phase": "scaling-up",
      "throughput": 1213.1685393258426,
      "totalRequests": 107972,
      "latency": {
        "max": 62.021631,
        "min": 0.338016,
        "mean": 0.50109,
        "pstdev": 0.5910839999999999,
        "percentiles": {
          "p50": 0.452575,
          "p75": 0.471007,
          "p80": 0.47707099999999997,
          "p90": 0.509695,
          "p95": 0.6242869999999999,
          "p99": 1.650303,
          "p999": 3.7478390000000004
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 138.07421875,
            "min": 129.44921875,
            "mean": 134.80026041666667
          },
          "cpu": {
            "max": 0.6666666666666672,
            "min": 0.40000000000000036,
            "mean": 0.5449275362318843
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 21.10546875,
            "min": 17.5625,
            "mean": 20.080078125
          },
          "cpu": {
            "max": 29.425920179294916,
            "min": 17.578554283107795,
            "mean": 23.209028920546633
          }
        }
      },
      "poolOverflow": 28,
      "upstreamConnections": 20,
      "counters": {
        "benchmark.http_2xx": {
          "value": 107972,
          "perSecond": 1213.1685393258426
        },
        "benchmark.pool_overflow": {
          "value": 28,
          "perSecond": 0.3146067415730337
        },
        "cluster_manager.cluster_added": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "default.total_match_count": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "membership_change": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "runtime.load_success": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "runtime.override_dir_not_exists": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "upstream_cx_http1_total": {
          "value": 20,
          "perSecond": 0.2247191011235955
        },
        "upstream_cx_rx_bytes_total": {
          "value": 16951604,
          "perSecond": 190467.4606741573
        },
        "upstream_cx_total": {
          "value": 20,
          "perSecond": 0.2247191011235955
        },
        "upstream_cx_tx_bytes_total": {
          "value": 4858740,
          "perSecond": 54592.58426966292
        },
        "upstream_rq_pending_overflow": {
          "value": 28,
          "perSecond": 0.3146067415730337
        },
        "upstream_rq_pending_total": {
          "value": 20,
          "perSecond": 0.2247191011235955
        },
        "upstream_rq_total": {
          "value": 107972,
          "perSecond": 1213.1685393258426
        }
      }
    },
    {
      "testName": "scaling up httproutes to 100 with 20 routes per hostname at 500 rps",
      "routes": 100,
      "routesPerHostname": 20,
      "phase": "scaling-up",
      "throughput": 2021.9887640449438,
      "totalRequests": 179957,
      "latency": {
        "max": 43.476991,
        "min": 0.334752,
        "mean": 0.627487,
        "pstdev": 0.5130640000000001,
        "percentiles": {
          "p50": 0.538111,
          "p75": 0.685567,
          "p80": 0.729183,
          "p90": 0.838623,
          "p95": 1.034655,
          "p99": 1.989183,
          "p999": 5.232895
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 143.86328125,
            "min": 135.98828125,
            "mean": 141.00911458333334
          },
          "cpu": {
            "max": 2.1333333333333293,
            "min": 0.5999999999999991,
            "mean": 0.96
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 24.46875,
            "min": 20.9453125,
            "mean": 23.750390625
          },
          "cpu": {
            "max": 45.63215434083601,
            "min": 31.460481667173738,
            "mean": 42.023295266338046
          }
        }
      },
      "poolOverflow": 43,
      "upstreamConnections": 34,
      "counters": {
        "benchmark.http_2xx": {
          "value": 179957,
          "perSecond": 2021.9887640449438
        },
        "benchmark.pool_overflow": {
          "value": 43,
          "perSecond": 0.48314606741573035
        },
        "cluster_manager.cluster_added": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "default.total_match_count": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "membership_change": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "runtime.load_success": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "runtime.override_dir_not_exists": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "upstream_cx_http1_total": {
          "value": 34,
          "perSecond": 0.38202247191011235
        },
        "upstream_cx_rx_bytes_total": {
          "value": 28253249,
          "perSecond": 317452.23595505615
        },
        "upstream_cx_total": {
          "value": 34,
          "perSecond": 0.38202247191011235
        },
        "upstream_cx_tx_bytes_total": {
          "value": 8098065,
          "perSecond": 90989.49438202247
        },
        "upstream_rq_pending_overflow": {
          "value": 43,
          "perSecond": 0.48314606741573035
        },
        "upstream_rq_pending_total": {
          "value": 34,
          "perSecond": 0.38202247191011235
        },
        "upstream_rq_total": {
          "value": 179957,
          "perSecond": 2021.9887640449438
        }
      }
    },
    {
      "testName": "scaling up httproutes to 300 with 60 routes per hostname at 800 rps",
      "routes": 300,
      "routesPerHostname": 60,
      "phase": "scaling-up",
      "throughput": 3197.3888888888887,
      "totalRequests": 287765,
      "latency": {
        "max": 127.82796699999999,
        "min": 0.31750399999999995,
        "mean": 1.0660479999999999,
        "pstdev": 2.687173,
        "percentiles": {
          "p50": 0.6213110000000001,
          "p75": 0.789471,
          "p80": 0.9023030000000001,
          "p90": 1.489087,
          "p95": 2.537599,
          "p99": 8.326655,
          "p999": 35.729406999999995
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 160.640625,
            "min": 147.44921875,
            "mean": 155.17122395833334
          },
          "cpu": {
            "max": 14.599999999999985,
            "min": 0.7996268408076062,
            "mean": 3.533348954225623
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 43.65234375,
            "min": 36.50390625,
            "mean": 41.31588541666667
          },
          "cpu": {
            "max": 72.59386514719847,
            "min": 39.46658190025678,
            "mean": 67.33667863407791
          }
        }
      },
      "poolOverflow": 233,
      "upstreamConnections": 158,
      "counters": {
        "benchmark.http_2xx": {
          "value": 287765,
          "perSecond": 3197.3888888888887
        },
        "benchmark.pool_overflow": {
          "value": 233,
          "perSecond": 2.588888888888889
        },
        "cluster_manager.cluster_added": {
          "value": 4,
          "perSecond": 0.044444444444444446
        },
        "default.total_match_count": {
          "value": 4,
          "perSecond": 0.044444444444444446
        },
        "membership_change": {
          "value": 4,
          "perSecond": 0.044444444444444446
        },
        "runtime.load_success": {
          "value": 1,
          "perSecond": 0.011111111111111112
        },
        "runtime.override_dir_not_exists": {
          "value": 1,
          "perSecond": 0.011111111111111112
        },
        "upstream_cx_http1_total": {
          "value": 158,
          "perSecond": 1.7555555555555555
        },
        "upstream_cx_rx_bytes_total": {
          "value": 45179105,
          "perSecond": 501990.05555555556
        },
        "upstream_cx_total": {
          "value": 158,
          "perSecond": 1.7555555555555555
        },
        "upstream_cx_tx_bytes_total": {
          "value": 12949515,
          "perSecond": 143883.5
        },
        "upstream_rq_pending_overflow": {
          "value": 233,
          "perSecond": 2.588888888888889
        },
        "upstream_rq_pending_total": {
          "value": 158,
          "perSecond": 1.7555555555555555
        },
        "upstream_rq_total": {
          "value": 287767,
          "perSecond": 3197.411111111111
        }
      }
    },
    {
      "testName": "scaling up httproutes to 500 with 100 routes per hostname at 1000 rps",
      "routes": 500,
      "routesPerHostname": 100,
      "phase": "scaling-up",
      "throughput": 4043.370786516854,
      "totalRequests": 359860,
      "latency": {
        "max": 311.181311,
        "min": 0.32880000000000004,
        "mean": 2.6840129999999998,
        "pstdev": 8.07624,
        "percentiles": {
          "p50": 0.909375,
          "p75": 1.609343,
          "p80": 1.936063,
          "p90": 3.9683829999999998,
          "p95": 7.810303,
          "p99": 47.722494999999995,
          "p999": 88.575999
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 182.953125,
            "min": 179.109375,
            "mean": 180.8984375
          },
          "cpu": {
            "max": 14.333333333333373,
            "min": 0.8666666666667312,
            "mean": 3.299999999999997
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 65.44140625,
            "min": 54.3203125,
            "mean": 60.487890625
          },
          "cpu": {
            "max": 86.80018261504732,
            "min": 54.84036747264346,
            "mean": 78.51619658727337
          }
        }
      },
      "poolOverflow": 136,
      "upstreamConnections": 264,
      "counters": {
        "benchmark.http_2xx": {
          "value": 359860,
          "perSecond": 4043.370786516854
        },
        "benchmark.pool_overflow": {
          "value": 136,
          "perSecond": 1.5280898876404494
        },
        "cluster_manager.cluster_added": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "default.total_match_count": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "membership_change": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "runtime.load_success": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "runtime.override_dir_not_exists": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "upstream_cx_http1_total": {
          "value": 264,
          "perSecond": 2.966292134831461
        },
        "upstream_cx_rx_bytes_total": {
          "value": 56498020,
          "perSecond": 634809.213483146
        },
        "upstream_cx_total": {
          "value": 264,
          "perSecond": 2.966292134831461
        },
        "upstream_cx_tx_bytes_total": {
          "value": 16193835,
          "perSecond": 181953.20224719102
        },
        "upstream_rq_pending_overflow": {
          "value": 136,
          "perSecond": 1.5280898876404494
        },
        "upstream_rq_pending_total": {
          "value": 264,
          "perSecond": 2.966292134831461
        },
        "upstream_rq_total": {
          "value": 359863,
          "perSecond": 4043.4044943820227
        }
      }
    },
    {
      "testName": "scaling up httproutes to 1000 with 200 routes per hostname at 2000 rps",
      "routes": 1000,
      "routesPerHostname": 200,
      "phase": "scaling-up",
      "throughput": 4130.112359550561,
      "totalRequests": 367580,
      "latency": {
        "max": 2694.053887,
        "min": 2.43712,
        "mean": 85.186393,
        "pstdev": 38.957474,
        "percentiles": {
          "p50": 83.673087,
          "p75": 96.436223,
          "p80": 99.55327899999999,
          "p90": 105.562111,
          "p95": 110.166015,
          "p99": 130.011135,
          "p999": 205.45535900000002
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 259.69140625,
            "min": 242.94140625,
            "mean": 251.144921875
          },
          "cpu": {
            "max": 19.400000000000166,
            "min": 1.1333333333330606,
            "mean": 4.05333333333335
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 101.18359375,
            "min": 93.171875,
            "mean": 98.41796875
          },
          "cpu": {
            "max": 98.72881713081625,
            "min": 98.02336306286693,
            "mean": 98.29580287079368
          }
        }
      },
      "poolOverflow": 50,
      "upstreamConnections": 350,
      "counters": {
        "benchmark.http_2xx": {
          "value": 367580,
          "perSecond": 4130.112359550561
        },
        "benchmark.pool_overflow": {
          "value": 50,
          "perSecond": 0.5617977528089888
        },
        "cluster_manager.cluster_added": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "default.total_match_count": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "membership_change": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "runtime.load_success": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "runtime.override_dir_not_exists": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "upstream_cx_http1_total": {
          "value": 350,
          "perSecond": 3.932584269662921
        },
        "upstream_cx_rx_bytes_total": {
          "value": 57710060,
          "perSecond": 648427.6404494382
        },
        "upstream_cx_total": {
          "value": 350,
          "perSecond": 3.932584269662921
        },
        "upstream_cx_tx_bytes_total": {
          "value": 16556850,
          "perSecond": 186032.0224719101
        },
        "upstream_rq_pending_overflow": {
          "value": 50,
          "perSecond": 0.5617977528089888
        },
        "upstream_rq_pending_total": {
          "value": 350,
          "perSecond": 3.932584269662921
        },
        "upstream_rq_total": {
          "value": 367930,
          "perSecond": 4134.044943820225
        }
      }
    },
    {
      "testName": "scaling down httproutes to 500 with 100 routes per hostname at 1000 rps",
      "routes": 500,
      "routesPerHostname": 100,
      "phase": "scaling-down",
      "throughput": 3996.6444444444446,
      "totalRequests": 359698,
      "latency": {
        "max": 184.909823,
        "min": 0.32712,
        "mean": 4.027954,
        "pstdev": 8.033471,
        "percentiles": {
          "p50": 1.112895,
          "p75": 2.441087,
          "p80": 3.504639,
          "p90": 11.503103000000001,
          "p95": 22.106111000000002,
          "p99": 36.769791000000005,
          "p999": 66.840575
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 235.921875,
            "min": 192.41015625,
            "mean": 197.97291666666666
          },
          "cpu": {
            "max": 10.33333333333341,
            "min": 1.1333333333334394,
            "mean": 3.3606060606060364
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 101.0390625,
            "min": 99.41796875,
            "mean": 100.57213541666667
          },
          "cpu": {
            "max": 86.02270408163261,
            "min": 85.8824175255062,
            "mean": 85.92917971088167
          }
        }
      },
      "poolOverflow": 278,
      "upstreamConnections": 122,
      "counters": {
        "benchmark.http_2xx": {
          "value": 359698,
          "perSecond": 3996.6444444444446
        },
        "benchmark.pool_overflow": {
          "value": 278,
          "perSecond": 3.088888888888889
        },
        "cluster_manager.cluster_added": {
          "value": 4,
          "perSecond": 0.044444444444444446
        },
        "default.total_match_count": {
          "value": 4,
          "perSecond": 0.044444444444444446
        },
        "membership_change": {
          "value": 4,
          "perSecond": 0.044444444444444446
        },
        "runtime.load_success": {
          "value": 1,
          "perSecond": 0.011111111111111112
        },
        "runtime.override_dir_not_exists": {
          "value": 1,
          "perSecond": 0.011111111111111112
        },
        "upstream_cx_http1_total": {
          "value": 122,
          "perSecond": 1.3555555555555556
        },
        "upstream_cx_rx_bytes_total": {
          "value": 56472586,
          "perSecond": 627473.1777777778
        },
        "upstream_cx_total": {
          "value": 122,
          "perSecond": 1.3555555555555556
        },
        "upstream_cx_tx_bytes_total": {
          "value": 16187310,
          "perSecond": 179859
        },
        "upstream_rq_pending_overflow": {
          "value": 278,
          "perSecond": 3.088888888888889
        },
        "upstream_rq_pending_total": {
          "value": 122,
          "perSecond": 1.3555555555555556
        },
        "upstream_rq_total": {
          "value": 359718,
          "perSecond": 3996.866666666667
        }
      }
    },
    {
      "testName": "scaling down httproutes to 300 with 60 routes per hostname at 800 rps",
      "routes": 300,
      "routesPerHostname": 60,
      "phase": "scaling-down",
      "throughput": 3196.3555555555554,
      "totalRequests": 287672,
      "latency": {
        "max": 89.858047,
        "min": 0.31809600000000005,
        "mean": 1.1837760000000002,
        "pstdev": 2.3675189999999997,
        "percentiles": {
          "p50": 0.630783,
          "p75": 0.890783,
          "p80": 1.024223,
          "p90": 1.881215,
          "p95": 3.319167,
          "p99": 11.196415,
          "p999": 33.734655000000004
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 190.35546875,
            "min": 159.66015625,
            "mean": 168.98958333333334
          },
          "cpu": {
            "max": 15.33537805040642,
            "min": 1.3333333333332575,
            "mean": 4.147075610081287
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 100.98046875,
            "min": 99.875,
            "mean": 100.70598958333333
          },
          "cpu": {
            "max": 0,
            "min": 0,
            "mean": 0
          }
        }
      },
      "poolOverflow": 324,
      "upstreamConnections": 76,
      "counters": {
        "benchmark.http_2xx": {
          "value": 287672,
          "perSecond": 3196.3555555555554
        },
        "benchmark.pool_overflow": {
          "value": 324,
          "perSecond": 3.6
        },
        "cluster_manager.cluster_added": {
          "value": 4,
          "perSecond": 0.044444444444444446
        },
        "default.total_match_count": {
          "value": 4,
          "perSecond": 0.044444444444444446
        },
        "membership_change": {
          "value": 4,
          "perSecond": 0.044444444444444446
        },
        "runtime.load_success": {
          "value": 1,
          "perSecond": 0.011111111111111112
        },
        "runtime.override_dir_not_exists": {
          "value": 1,
          "perSecond": 0.011111111111111112
        },
        "upstream_cx_http1_total": {
          "value": 76,
          "perSecond": 0.8444444444444444
        },
        "upstream_cx_rx_bytes_total": {
          "value": 45164504,
          "perSecond": 501827.8222222222
        },
        "upstream_cx_total": {
          "value": 76,
          "perSecond": 0.8444444444444444
        },
        "upstream_cx_tx_bytes_total": {
          "value": 12945420,
          "perSecond": 143838
        },
        "upstream_rq_pending_overflow": {
          "value": 324,
          "perSecond": 3.6
        },
        "upstream_rq_pending_total": {
          "value": 76,
          "perSecond": 0.8444444444444444
        },
        "upstream_rq_total": {
          "value": 287676,
          "perSecond": 3196.4
        }
      }
    },
    {
      "testName": "scaling down httproutes to 100 with 20 routes per hostname at 500 rps",
      "routes": 100,
      "routesPerHostname": 20,
      "phase": "scaling-down",
      "throughput": 2021.0786516853932,
      "totalRequests": 179876,
      "latency": {
        "max": 96.821247,
        "min": 0.33432,
        "mean": 0.595713,
        "pstdev": 0.579524,
        "percentiles": {
          "p50": 0.48523099999999997,
          "p75": 0.5668150000000001,
          "p80": 0.602399,
          "p90": 0.743839,
          "p95": 1.046335,
          "p99": 2.537983,
          "p999": 6.988543
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 155.59765625,
            "min": 148.33984375,
            "mean": 152.67083333333332
          },
          "cpu": {
            "max": 2.2666666666665,
            "min": 1.1999999999996664,
            "mean": 1.503030303030297
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 100.8515625,
            "min": 99.8203125,
            "mean": 100.20807291666667
          },
          "cpu": {
            "max": 49.27016653856005,
            "min": 30.64761968187194,
            "mean": 38.625750565197414
          }
        }
      },
      "poolOverflow": 116,
      "upstreamConnections": 43,
      "counters": {
        "benchmark.http_2xx": {
          "value": 179876,
          "perSecond": 2021.0786516853932
        },
        "benchmark.pool_overflow": {
          "value": 116,
          "perSecond": 1.303370786516854
        },
        "cluster_manager.cluster_added": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "default.total_match_count": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "membership_change": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "runtime.load_success": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "runtime.override_dir_not_exists": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "upstream_cx_http1_total": {
          "value": 43,
          "perSecond": 0.48314606741573035
        },
        "upstream_cx_rx_bytes_total": {
          "value": 28240532,
          "perSecond": 317309.34831460676
        },
        "upstream_cx_total": {
          "value": 43,
          "perSecond": 0.48314606741573035
        },
        "upstream_cx_tx_bytes_total": {
          "value": 8094420,
          "perSecond": 90948.53932584269
        },
        "upstream_rq_pending_overflow": {
          "value": 116,
          "perSecond": 1.303370786516854
        },
        "upstream_rq_pending_total": {
          "value": 43,
          "perSecond": 0.48314606741573035
        },
        "upstream_rq_total": {
          "value": 179876,
          "perSecond": 2021.0786516853932
        }
      }
    },
    {
      "testName": "scaling down httproutes to 50 with 10 routes per hostname at 300 rps",
      "routes": 50,
      "routesPerHostname": 10,
      "phase": "scaling-down",
      "throughput": 1212.9662921348315,
      "totalRequests": 107954,
      "latency": {
        "max": 72.937471,
        "min": 0.345136,
        "mean": 0.524396,
        "pstdev": 1.0432620000000001,
        "percentiles": {
          "p50": 0.455439,
          "p75": 0.474527,
          "p80": 0.481087,
          "p90": 0.523599,
          "p95": 0.661343,
          "p99": 1.813119,
          "p999": 5.892351
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 155.2890625,
            "min": 146.2578125,
            "mean": 149.36145833333333
          },
          "cpu": {
            "max": 2.999999999999924,
            "min": 1.2000000000000455,
            "mean": 1.6305555555555253
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 100.84375,
            "min": 100.10546875,
            "mean": 100.42630208333334
          },
          "cpu": {
            "max": 29.78298560844796,
            "min": 17.16146153762655,
            "mean": 23.252715920055536
          }
        }
      },
      "poolOverflow": 46,
      "upstreamConnections": 29,
      "counters": {
        "benchmark.http_2xx": {
          "value": 107954,
          "perSecond": 1212.9662921348315
        },
        "benchmark.pool_overflow": {
          "value": 46,
          "perSecond": 0.5168539325842697
        },
        "cluster_manager.cluster_added": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "default.total_match_count": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "membership_change": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "runtime.load_success": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "runtime.override_dir_not_exists": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "upstream_cx_http1_total": {
          "value": 29,
          "perSecond": 0.3258426966292135
        },
        "upstream_cx_rx_bytes_total": {
          "value": 16948778,
          "perSecond": 190435.70786516854
        },
        "upstream_cx_total": {
          "value": 29,
          "perSecond": 0.3258426966292135
        },
        "upstream_cx_tx_bytes_total": {
          "value": 4857930,
          "perSecond": 54583.48314606742
        },
        "upstream_rq_pending_overflow": {
          "value": 46,
          "perSecond": 0.5168539325842697
        },
        "upstream_rq_pending_total": {
          "value": 29,
          "perSecond": 0.3258426966292135
        },
        "upstream_rq_total": {
          "value": 107954,
          "perSecond": 1212.9662921348315
        }
      }
    },
    {
      "testName": "scaling down httproutes to 10 with 2 routes per hostname at 100 rps",
      "routes": 10,
      "routesPerHostname": 2,
      "phase": "scaling-down",
      "throughput": 404.4831460674157,
      "totalRequests": 35999,
      "latency": {
        "max": 44.038143000000005,
        "min": 0.35963199999999995,
        "mean": 0.516482,
        "pstdev": 0.49885900000000005,
        "percentiles": {
          "p50": 0.467807,
          "p75": 0.487471,
          "p80": 0.4926070000000001,
          "p90": 0.5197430000000001,
          "p95": 0.610975,
          "p99": 1.618879,
          "p999": 4.978943
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 153.875,
            "min": 140.96484375,
            "mean": 147.369140625
          },
          "cpu": {
            "max": 1.3333333333332578,
            "min": 1.1333333333334394,
            "mean": 1.2424242424242493
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 100.15625,
            "min": 99.7890625,
            "mean": 100.00729166666666
          },
          "cpu": {
            "max": 10.415879548306327,
            "min": 10.402776074474259,
            "mean": 10.410374464202
          }
        }
      },
      "poolOverflow": 1,
      "upstreamConnections": 9,
      "counters": {
        "benchmark.http_2xx": {
          "value": 35999,
          "perSecond": 404.4831460674157
        },
        "benchmark.pool_overflow": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "cluster_manager.cluster_added": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "default.total_match_count": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "membership_change": {
          "value": 4,
          "perSecond": 0.0449438202247191
        },
        "runtime.load_success": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "runtime.override_dir_not_exists": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "upstream_cx_http1_total": {
          "value": 9,
          "perSecond": 0.10112359550561797
        },
        "upstream_cx_rx_bytes_total": {
          "value": 5651843,
          "perSecond": 63503.85393258427
        },
        "upstream_cx_total": {
          "value": 9,
          "perSecond": 0.10112359550561797
        },
        "upstream_cx_tx_bytes_total": {
          "value": 1619955,
          "perSecond": 18201.74157303371
        },
        "upstream_rq_pending_overflow": {
          "value": 1,
          "perSecond": 0.011235955056179775
        },
        "upstream_rq_pending_total": {
          "value": 9,
          "perSecond": 0.10112359550561797
        },
        "upstream_rq_total": {
          "value": 35999,
          "perSecond": 404.4831460674157
        }
      }
    }
  ]
};
