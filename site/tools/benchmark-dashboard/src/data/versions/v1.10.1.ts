import { TestSuite } from '../types';

// Benchmark data extracted from release artifact for version 1.10.1
// Generated from benchmark_result.json

export const benchmarkData: TestSuite = {
  "metadata": {
    "version": "1.10.1",
    "runId": "1.10.1-release-2026-12-10",
    "date": "2026-12-10T04:33:45Z",
    "environment": "GitHub Release",
    "description": "Benchmark results for version 1.10.1 from release artifacts",
    "downloadUrl": "https://github.com/envoyproxy/gateway/releases/download/v1.10.1/benchmark_report.zip",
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
      "throughput": 404.4269662921348,
      "totalRequests": 35994,
      "latency": {
        "max": 71.983103,
        "min": 0.29760000000000003,
        "mean": 0.39552499999999996,
        "pstdev": 0.545544,
        "percentiles": {
          "p50": 0.366175,
          "p75": 0.379439,
          "p80": 0.38294300000000003,
          "p90": 0.39671900000000004,
          "p95": 0.434063,
          "p99": 1.037439,
          "p999": 3.242239
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 136.28515625,
            "min": 110.23828125,
            "mean": 129.52109375
          },
          "cpu": {
            "max": 0.46666666666666634,
            "min": 0.20000000000000018,
            "mean": 0.33055555555555555
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 18.4453125,
            "min": 14.6875,
            "mean": 17.432516163793103
          },
          "cpu": {
            "max": 8.113298754077322,
            "min": 4.922040914721296,
            "mean": 7.138694929689027
          }
        }
      },
      "poolOverflow": 6,
      "upstreamConnections": 7,
      "counters": {
        "benchmark.http_2xx": {
          "value": 35994,
          "perSecond": 404.4269662921348
        },
        "benchmark.pool_overflow": {
          "value": 6,
          "perSecond": 0.06741573033707865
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
          "value": 7,
          "perSecond": 0.07865168539325842
        },
        "upstream_cx_rx_bytes_total": {
          "value": 5651058,
          "perSecond": 63495.03370786517
        },
        "upstream_cx_total": {
          "value": 7,
          "perSecond": 0.07865168539325842
        },
        "upstream_cx_tx_bytes_total": {
          "value": 1619730,
          "perSecond": 18199.213483146068
        },
        "upstream_rq_pending_overflow": {
          "value": 6,
          "perSecond": 0.06741573033707865
        },
        "upstream_rq_pending_total": {
          "value": 7,
          "perSecond": 0.07865168539325842
        },
        "upstream_rq_total": {
          "value": 35994,
          "perSecond": 404.4269662921348
        }
      }
    },
    {
      "testName": "scaling up httproutes to 50 with 10 routes per hostname at 300 rps",
      "routes": 50,
      "routesPerHostname": 10,
      "phase": "scaling-up",
      "throughput": 1213.2247191011236,
      "totalRequests": 107977,
      "latency": {
        "max": 64.987135,
        "min": 0.260752,
        "mean": 0.366794,
        "pstdev": 0.458304,
        "percentiles": {
          "p50": 0.345215,
          "p75": 0.357375,
          "p80": 0.361343,
          "p90": 0.373647,
          "p95": 0.406383,
          "p99": 0.953695,
          "p999": 2.707455
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 142.75390625,
            "min": 134.44921875,
            "mean": 138.309375
          },
          "cpu": {
            "max": 0.4666666666666671,
            "min": 0.3333333333333336,
            "mean": 0.4144927536231881
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 21.8046875,
            "min": 18.171875,
            "mean": 20.760416666666668
          },
          "cpu": {
            "max": 22.68548982694954,
            "min": 12.275928313206377,
            "mean": 19.74804199758074
          }
        }
      },
      "poolOverflow": 23,
      "upstreamConnections": 18,
      "counters": {
        "benchmark.http_2xx": {
          "value": 107977,
          "perSecond": 1213.2247191011236
        },
        "benchmark.pool_overflow": {
          "value": 23,
          "perSecond": 0.25842696629213485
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
          "value": 18,
          "perSecond": 0.20224719101123595
        },
        "upstream_cx_rx_bytes_total": {
          "value": 16952389,
          "perSecond": 190476.2808988764
        },
        "upstream_cx_total": {
          "value": 18,
          "perSecond": 0.20224719101123595
        },
        "upstream_cx_tx_bytes_total": {
          "value": 4858965,
          "perSecond": 54595.11235955056
        },
        "upstream_rq_pending_overflow": {
          "value": 23,
          "perSecond": 0.25842696629213485
        },
        "upstream_rq_pending_total": {
          "value": 18,
          "perSecond": 0.20224719101123595
        },
        "upstream_rq_total": {
          "value": 107977,
          "perSecond": 1213.2247191011236
        }
      }
    },
    {
      "testName": "scaling up httproutes to 100 with 20 routes per hostname at 500 rps",
      "routes": 100,
      "routesPerHostname": 20,
      "phase": "scaling-up",
      "throughput": 1999.888888888889,
      "totalRequests": 179990,
      "latency": {
        "max": 14.706175,
        "min": 0.24194400000000002,
        "mean": 0.360873,
        "pstdev": 0.16793,
        "percentiles": {
          "p50": 0.342111,
          "p75": 0.353887,
          "p80": 0.357983,
          "p90": 0.375199,
          "p95": 0.419663,
          "p99": 1.013919,
          "p999": 2.305535
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 145.55859375,
            "min": 139.93359375,
            "mean": 143.90260416666666
          },
          "cpu": {
            "max": 0.600000000000002,
            "min": 0.40000000000000036,
            "mean": 0.4944444444444445
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 25.875,
            "min": 21.8046875,
            "mean": 24.87890625
          },
          "cpu": {
            "max": 37.37245059073337,
            "min": 24.983044876680776,
            "mean": 35.93860321064099
          }
        }
      },
      "poolOverflow": 10,
      "upstreamConnections": 16,
      "counters": {
        "benchmark.http_2xx": {
          "value": 179990,
          "perSecond": 1999.888888888889
        },
        "benchmark.pool_overflow": {
          "value": 10,
          "perSecond": 0.1111111111111111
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
          "value": 16,
          "perSecond": 0.17777777777777778
        },
        "upstream_cx_rx_bytes_total": {
          "value": 28258430,
          "perSecond": 313982.55555555556
        },
        "upstream_cx_total": {
          "value": 16,
          "perSecond": 0.17777777777777778
        },
        "upstream_cx_tx_bytes_total": {
          "value": 8099550,
          "perSecond": 89995
        },
        "upstream_rq_pending_overflow": {
          "value": 10,
          "perSecond": 0.1111111111111111
        },
        "upstream_rq_pending_total": {
          "value": 16,
          "perSecond": 0.17777777777777778
        },
        "upstream_rq_total": {
          "value": 179990,
          "perSecond": 1999.888888888889
        }
      }
    },
    {
      "testName": "scaling up httproutes to 300 with 60 routes per hostname at 800 rps",
      "routes": 300,
      "routesPerHostname": 60,
      "phase": "scaling-up",
      "throughput": 3198.9666666666667,
      "totalRequests": 287907,
      "latency": {
        "max": 126.47219100000001,
        "min": 0.229848,
        "mean": 0.381597,
        "pstdev": 0.700797,
        "percentiles": {
          "p50": 0.327055,
          "p75": 0.358303,
          "p80": 0.383183,
          "p90": 0.472047,
          "p95": 0.6198710000000001,
          "p99": 1.225919,
          "p999": 2.731007
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 161.19140625,
            "min": 153.67578125,
            "mean": 158.94088541666667
          },
          "cpu": {
            "max": 11.733333333333345,
            "min": 0.533333333333322,
            "mean": 2.588888888888888
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 40.8984375,
            "min": 37.64453125,
            "mean": 40.18723958333333
          },
          "cpu": {
            "max": 52.38158497819175,
            "min": 35.77400346085605,
            "mean": 49.06006867472462
          }
        }
      },
      "poolOverflow": 93,
      "upstreamConnections": 29,
      "counters": {
        "benchmark.http_2xx": {
          "value": 287907,
          "perSecond": 3198.9666666666667
        },
        "benchmark.pool_overflow": {
          "value": 93,
          "perSecond": 1.0333333333333334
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
          "value": 29,
          "perSecond": 0.32222222222222224
        },
        "upstream_cx_rx_bytes_total": {
          "value": 45201399,
          "perSecond": 502237.76666666666
        },
        "upstream_cx_total": {
          "value": 29,
          "perSecond": 0.32222222222222224
        },
        "upstream_cx_tx_bytes_total": {
          "value": 12955815,
          "perSecond": 143953.5
        },
        "upstream_rq_pending_overflow": {
          "value": 93,
          "perSecond": 1.0333333333333334
        },
        "upstream_rq_pending_total": {
          "value": 29,
          "perSecond": 0.32222222222222224
        },
        "upstream_rq_total": {
          "value": 287907,
          "perSecond": 3198.9666666666667
        }
      }
    },
    {
      "testName": "scaling up httproutes to 500 with 100 routes per hostname at 1000 rps",
      "routes": 500,
      "routesPerHostname": 100,
      "phase": "scaling-up",
      "throughput": 3999.733333333333,
      "totalRequests": 359976,
      "latency": {
        "max": 20.837375,
        "min": 0.215472,
        "mean": 0.502343,
        "pstdev": 0.32895,
        "percentiles": {
          "p50": 0.436719,
          "p75": 0.48527899999999996,
          "p80": 0.507311,
          "p90": 0.6361589999999999,
          "p95": 0.886911,
          "p99": 1.814079,
          "p999": 4.408063
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 179.8203125,
            "min": 173.73046875,
            "mean": 176.93971354166666
          },
          "cpu": {
            "max": 10.600000000000023,
            "min": 0.6000000000000227,
            "mean": 2.600000000000003
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 56.11328125,
            "min": 53.3359375,
            "mean": 55.615234375
          },
          "cpu": {
            "max": 63.99225932214054,
            "min": 40.78316709479776,
            "mean": 61.76444094365489
          }
        }
      },
      "poolOverflow": 22,
      "upstreamConnections": 42,
      "counters": {
        "benchmark.http_2xx": {
          "value": 359976,
          "perSecond": 3999.733333333333
        },
        "benchmark.pool_overflow": {
          "value": 22,
          "perSecond": 0.24444444444444444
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
          "value": 42,
          "perSecond": 0.4666666666666667
        },
        "upstream_cx_rx_bytes_total": {
          "value": 56516232,
          "perSecond": 627958.1333333333
        },
        "upstream_cx_total": {
          "value": 42,
          "perSecond": 0.4666666666666667
        },
        "upstream_cx_tx_bytes_total": {
          "value": 16199010,
          "perSecond": 179989
        },
        "upstream_rq_pending_overflow": {
          "value": 22,
          "perSecond": 0.24444444444444444
        },
        "upstream_rq_pending_total": {
          "value": 42,
          "perSecond": 0.4666666666666667
        },
        "upstream_rq_total": {
          "value": 359978,
          "perSecond": 3999.7555555555555
        }
      }
    },
    {
      "testName": "scaling up httproutes to 1000 with 200 routes per hostname at 2000 rps",
      "routes": 1000,
      "routesPerHostname": 200,
      "phase": "scaling-up",
      "throughput": 7698.112359550561,
      "totalRequests": 685132,
      "latency": {
        "max": 674.398207,
        "min": 0.233232,
        "mean": 35.459825,
        "pstdev": 23.386958,
        "percentiles": {
          "p50": 42.612735,
          "p75": 50.999295000000004,
          "p80": 53.301247000000004,
          "p90": 59.205631000000004,
          "p95": 63.811583000000006,
          "p99": 71.700479,
          "p999": 135.077887
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 255.4140625,
            "min": 230.796875,
            "mean": 246.94427083333332
          },
          "cpu": {
            "max": 11.266666666666653,
            "min": 0.8666666666666363,
            "mean": 2.9755555555555655
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 107.16015625,
            "min": 88.77734375,
            "mean": 103.88098958333333
          },
          "cpu": {
            "max": 99.44034063649435,
            "min": 58.37689339680659,
            "mean": 90.72781632014025
          }
        }
      },
      "poolOverflow": 35,
      "upstreamConnections": 365,
      "counters": {
        "benchmark.http_2xx": {
          "value": 685132,
          "perSecond": 7698.112359550561
        },
        "benchmark.pool_overflow": {
          "value": 35,
          "perSecond": 0.39325842696629215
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
          "value": 365,
          "perSecond": 4.101123595505618
        },
        "upstream_cx_rx_bytes_total": {
          "value": 107565724,
          "perSecond": 1208603.6404494382
        },
        "upstream_cx_total": {
          "value": 365,
          "perSecond": 4.101123595505618
        },
        "upstream_cx_tx_bytes_total": {
          "value": 30847365,
          "perSecond": 346599.606741573
        },
        "upstream_rq_pending_overflow": {
          "value": 35,
          "perSecond": 0.39325842696629215
        },
        "upstream_rq_pending_total": {
          "value": 365,
          "perSecond": 4.101123595505618
        },
        "upstream_rq_total": {
          "value": 685497,
          "perSecond": 7702.213483146067
        }
      }
    },
    {
      "testName": "scaling down httproutes to 500 with 100 routes per hostname at 1000 rps",
      "routes": 500,
      "routesPerHostname": 100,
      "phase": "scaling-down",
      "throughput": 3996.4444444444443,
      "totalRequests": 359680,
      "latency": {
        "max": 114.90099099999999,
        "min": 0.20369600000000002,
        "mean": 0.601862,
        "pstdev": 1.424085,
        "percentiles": {
          "p50": 0.456447,
          "p75": 0.513951,
          "p80": 0.545151,
          "p90": 0.733055,
          "p95": 1.095615,
          "p99": 3.1535349999999998,
          "p999": 11.923967000000001
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 264.03515625,
            "min": 192.92578125,
            "mean": 210.52278645833334
          },
          "cpu": {
            "max": 10,
            "min": 0.8666666666666363,
            "mean": 2.8472222222221997
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 107.1171875,
            "min": 105.69921875,
            "mean": 106.69921875
          },
          "cpu": {
            "max": 66.4690696206166,
            "min": 39.006041129369,
            "mean": 57.311980026015455
          }
        }
      },
      "poolOverflow": 320,
      "upstreamConnections": 78,
      "counters": {
        "benchmark.http_2xx": {
          "value": 359680,
          "perSecond": 3996.4444444444443
        },
        "benchmark.pool_overflow": {
          "value": 320,
          "perSecond": 3.5555555555555554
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
          "value": 78,
          "perSecond": 0.8666666666666667
        },
        "upstream_cx_rx_bytes_total": {
          "value": 56469760,
          "perSecond": 627441.7777777778
        },
        "upstream_cx_total": {
          "value": 78,
          "perSecond": 0.8666666666666667
        },
        "upstream_cx_tx_bytes_total": {
          "value": 16185600,
          "perSecond": 179840
        },
        "upstream_rq_pending_overflow": {
          "value": 320,
          "perSecond": 3.5555555555555554
        },
        "upstream_rq_pending_total": {
          "value": 78,
          "perSecond": 0.8666666666666667
        },
        "upstream_rq_total": {
          "value": 359680,
          "perSecond": 3996.4444444444443
        }
      }
    },
    {
      "testName": "scaling down httproutes to 300 with 60 routes per hostname at 800 rps",
      "routes": 300,
      "routesPerHostname": 60,
      "phase": "scaling-down",
      "throughput": 3196.211111111111,
      "totalRequests": 287659,
      "latency": {
        "max": 80.146431,
        "min": 0.22075999999999998,
        "mean": 0.458778,
        "pstdev": 1.13109,
        "percentiles": {
          "p50": 0.330623,
          "p75": 0.38582299999999997,
          "p80": 0.435263,
          "p90": 0.569951,
          "p95": 0.8328949999999999,
          "p99": 2.304255,
          "p999": 13.280767
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 199.89453125,
            "min": 164.1171875,
            "mean": 172.09817708333333
          },
          "cpu": {
            "max": 3.799999999999955,
            "min": 0.9333333333332423,
            "mean": 1.663492063492039
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 107.15234375,
            "min": 106.39453125,
            "mean": 106.849609375
          },
          "cpu": {
            "max": 57.14288234822337,
            "min": 55.063059132719886,
            "mean": 55.74289538697644
          }
        }
      },
      "poolOverflow": 341,
      "upstreamConnections": 59,
      "counters": {
        "benchmark.http_2xx": {
          "value": 287659,
          "perSecond": 3196.211111111111
        },
        "benchmark.pool_overflow": {
          "value": 341,
          "perSecond": 3.7888888888888888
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
          "value": 59,
          "perSecond": 0.6555555555555556
        },
        "upstream_cx_rx_bytes_total": {
          "value": 45162463,
          "perSecond": 501805.14444444445
        },
        "upstream_cx_total": {
          "value": 59,
          "perSecond": 0.6555555555555556
        },
        "upstream_cx_tx_bytes_total": {
          "value": 12944655,
          "perSecond": 143829.5
        },
        "upstream_rq_pending_overflow": {
          "value": 341,
          "perSecond": 3.7888888888888888
        },
        "upstream_rq_pending_total": {
          "value": 59,
          "perSecond": 0.6555555555555556
        },
        "upstream_rq_total": {
          "value": 287659,
          "perSecond": 3196.211111111111
        }
      }
    },
    {
      "testName": "scaling down httproutes to 100 with 20 routes per hostname at 500 rps",
      "routes": 100,
      "routesPerHostname": 20,
      "phase": "scaling-down",
      "throughput": 1996.2555555555555,
      "totalRequests": 179663,
      "latency": {
        "max": 101.314559,
        "min": 0.241416,
        "mean": 0.402262,
        "pstdev": 1.1496279999999999,
        "percentiles": {
          "p50": 0.34745499999999996,
          "p75": 0.36555099999999996,
          "p80": 0.370207,
          "p90": 0.392687,
          "p95": 0.483087,
          "p99": 1.3713270000000002,
          "p999": 5.183743
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 170.76953125,
            "min": 147.90625,
            "mean": 155.84088541666668
          },
          "cpu": {
            "max": 5.200000000000007,
            "min": 0.7999999999998407,
            "mean": 1.833333333333324
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 107.015625,
            "min": 106.4140625,
            "mean": 106.57864583333334
          },
          "cpu": {
            "max": 36.843889153673466,
            "min": 36.69951934535615,
            "mean": 36.78078863373698
          }
        }
      },
      "poolOverflow": 336,
      "upstreamConnections": 39,
      "counters": {
        "benchmark.http_2xx": {
          "value": 179663,
          "perSecond": 1996.2555555555555
        },
        "benchmark.pool_overflow": {
          "value": 336,
          "perSecond": 3.7333333333333334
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
          "value": 39,
          "perSecond": 0.43333333333333335
        },
        "upstream_cx_rx_bytes_total": {
          "value": 28207091,
          "perSecond": 313412.1222222222
        },
        "upstream_cx_total": {
          "value": 39,
          "perSecond": 0.43333333333333335
        },
        "upstream_cx_tx_bytes_total": {
          "value": 8084880,
          "perSecond": 89832
        },
        "upstream_rq_pending_overflow": {
          "value": 336,
          "perSecond": 3.7333333333333334
        },
        "upstream_rq_pending_total": {
          "value": 39,
          "perSecond": 0.43333333333333335
        },
        "upstream_rq_total": {
          "value": 179664,
          "perSecond": 1996.2666666666667
        }
      }
    },
    {
      "testName": "scaling down httproutes to 50 with 10 routes per hostname at 300 rps",
      "routes": 50,
      "routesPerHostname": 10,
      "phase": "scaling-down",
      "throughput": 1212.6067415730338,
      "totalRequests": 107922,
      "latency": {
        "max": 62.468095,
        "min": 0.262752,
        "mean": 0.378944,
        "pstdev": 0.5333370000000001,
        "percentiles": {
          "p50": 0.349791,
          "p75": 0.36212700000000003,
          "p80": 0.366079,
          "p90": 0.380271,
          "p95": 0.417999,
          "p99": 1.068863,
          "p999": 3.7987830000000002
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 158.40625,
            "min": 149.1015625,
            "mean": 152.28411458333332
          },
          "cpu": {
            "max": 1.0000000000000377,
            "min": 0.8666666666666363,
            "mean": 0.9365079365079422
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 106.74609375,
            "min": 106.21484375,
            "mean": 106.54309895833333
          },
          "cpu": {
            "max": 22.56221081362111,
            "min": 15.088896674414773,
            "mean": 18.82555374401794
          }
        }
      },
      "poolOverflow": 78,
      "upstreamConnections": 24,
      "counters": {
        "benchmark.http_2xx": {
          "value": 107922,
          "perSecond": 1212.6067415730338
        },
        "benchmark.pool_overflow": {
          "value": 78,
          "perSecond": 0.8764044943820225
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
          "value": 24,
          "perSecond": 0.2696629213483146
        },
        "upstream_cx_rx_bytes_total": {
          "value": 16943754,
          "perSecond": 190379.2584269663
        },
        "upstream_cx_total": {
          "value": 24,
          "perSecond": 0.2696629213483146
        },
        "upstream_cx_tx_bytes_total": {
          "value": 4856490,
          "perSecond": 54567.30337078652
        },
        "upstream_rq_pending_overflow": {
          "value": 78,
          "perSecond": 0.8764044943820225
        },
        "upstream_rq_pending_total": {
          "value": 24,
          "perSecond": 0.2696629213483146
        },
        "upstream_rq_total": {
          "value": 107922,
          "perSecond": 1212.6067415730338
        }
      }
    },
    {
      "testName": "scaling down httproutes to 10 with 2 routes per hostname at 100 rps",
      "routes": 10,
      "routesPerHostname": 2,
      "phase": "scaling-down",
      "throughput": 400,
      "totalRequests": 36000,
      "latency": {
        "max": 13.003262999999999,
        "min": 0.296192,
        "mean": 0.387266,
        "pstdev": 0.233438,
        "percentiles": {
          "p50": 0.362671,
          "p75": 0.374079,
          "p80": 0.377631,
          "p90": 0.392351,
          "p95": 0.44383900000000004,
          "p99": 1.058495,
          "p999": 3.0146550000000003
        }
      },
      "resources": {
        "envoyGateway": {
          "memory": {
            "max": 152.63671875,
            "min": 148.5078125,
            "mean": 151.13307291666666
          },
          "cpu": {
            "max": 1.066666666666644,
            "min": 0.8666666666666363,
            "mean": 0.9507246376811601
          }
        },
        "envoyProxy": {
          "memory": {
            "max": 106.7109375,
            "min": 106.1796875,
            "mean": 106.26341145833334
          },
          "cpu": {
            "max": 7.922733139722318,
            "min": 5.455525582912077,
            "mean": 7.481495938222348
          }
        }
      },
      "poolOverflow": 0,
      "upstreamConnections": 7,
      "counters": {
        "benchmark.http_2xx": {
          "value": 36000,
          "perSecond": 400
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
          "value": 7,
          "perSecond": 0.07777777777777778
        },
        "upstream_cx_rx_bytes_total": {
          "value": 5652000,
          "perSecond": 62800
        },
        "upstream_cx_total": {
          "value": 7,
          "perSecond": 0.07777777777777778
        },
        "upstream_cx_tx_bytes_total": {
          "value": 1620000,
          "perSecond": 18000
        },
        "upstream_rq_pending_total": {
          "value": 7,
          "perSecond": 0.07777777777777778
        },
        "upstream_rq_total": {
          "value": 36000,
          "perSecond": 400
        }
      }
    }
  ]
};
