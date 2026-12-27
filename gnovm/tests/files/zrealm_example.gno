// PKGPATH: gno.land/r/example
package example

import (
	"gno.land/p/archive/dom"
)

var gPlot *dom.Plot

func init() {
	gPlot = &dom.Plot{Name: "First Plot"}
}

func main(cur realm) {
	gPlot.AddPost("TEST_TITLE", "TEST_BODY")
	println(gPlot.String())
}

// Output:
// # [plot] First Plot
//
// ## TEST_TITLE
// TEST_BODY

// Realm:
// finalizerealm["gno.land/r/example"]
// c[0ffd45e074aa1b8df562907c95ad97526b7ca187:14](259)={
//     "Fields": [
//         {
//             "T": {
//                 "@type": "/gno.PointerType",
//                 "Elt": {
//                     "@type": "/gno.RefType",
//                     "ID": "gno.land/p/nt/avl/v0.Node"
//                 },
//                 "Mut": true
//             }
//         }
//     ],
//     "ObjectInfo": {
//         "ID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:14",
//         "LastObjectSize": "259",
//         "ModTime": "0",
//         "OwnerID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:13",
//         "RefCount": "1"
//     }
// }
// c[0ffd45e074aa1b8df562907c95ad97526b7ca187:13](485)={
//     "Fields": [
//         {
//             "T": {
//                 "@type": "/gno.PrimitiveType",
//                 "value": "16"
//             },
//             "V": {
//                 "@type": "/gno.StringValue",
//                 "value": "TEST_TITLE"
//             }
//         },
//         {
//             "T": {
//                 "@type": "/gno.PrimitiveType",
//                 "value": "16"
//             },
//             "V": {
//                 "@type": "/gno.StringValue",
//                 "value": "TEST_BODY"
//             }
//         },
//         {
//             "T": {
//                 "@type": "/gno.RefType",
//                 "ID": "gno.land/p/nt/avl/v0.Tree"
//             },
//             "V": {
//                 "@type": "/gno.RefValue",
//                 "Hash": "52ba0aaaa365d916c2799690b9d62dda5390554d",
//                 "ObjectID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:14"
//             }
//         }
//     ],
//     "ObjectInfo": {
//         "ID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:13",
//         "LastObjectSize": "485",
//         "ModTime": "0",
//         "OwnerID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:12",
//         "RefCount": "1"
//     }
// }
// c[0ffd45e074aa1b8df562907c95ad97526b7ca187:12](346)={
//     "ObjectInfo": {
//         "ID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:12",
//         "LastObjectSize": "346",
//         "ModTime": "0",
//         "OwnerID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:11",
//         "RefCount": "1"
//     },
//     "Value": {
//         "T": {
//             "@type": "/gno.RefType",
//             "ID": "gno.land/p/archive/dom.Post"
//         },
//         "V": {
//             "@type": "/gno.RefValue",
//             "Hash": "bcd9cd54c46ac2595bfe286cd144c667f025039b",
//             "ObjectID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:13"
//         }
//     }
// }
// c[0ffd45e074aa1b8df562907c95ad97526b7ca187:11](703)={
//     "Fields": [
//         {
//             "T": {
//                 "@type": "/gno.PrimitiveType",
//                 "value": "16"
//             },
//             "V": {
//                 "@type": "/gno.StringValue",
//                 "value": "0"
//             }
//         },
//         {
//             "T": {
//                 "@type": "/gno.PointerType",
//                 "Elt": {
//                     "@type": "/gno.RefType",
//                     "ID": "gno.land/p/archive/dom.Post"
//                 }
//             },
//             "V": {
//                 "@type": "/gno.PointerValue",
//                 "Base": {
//                     "@type": "/gno.RefValue",
//                     "Hash": "accab7b06e9d0bb9955976d3dfdc24db966a9a37",
//                     "ObjectID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:12"
//                 },
//                 "Index": "0",
//                 "TV": null
//             }
//         },
//         {},
//         {
//             "T": {
//                 "@type": "/gno.PrimitiveType",
//                 "value": "64"
//             }
//         },
//         {
//             "N": "AQAAAAAAAAA=",
//             "T": {
//                 "@type": "/gno.PrimitiveType",
//                 "value": "32"
//             }
//         },
//         {
//             "T": {
//                 "@type": "/gno.PointerType",
//                 "Elt": {
//                     "@type": "/gno.RefType",
//                     "ID": "gno.land/p/nt/avl/v0.Node"
//                 },
//                 "Mut": true
//             }
//         },
//         {
//             "T": {
//                 "@type": "/gno.PointerType",
//                 "Elt": {
//                     "@type": "/gno.RefType",
//                     "ID": "gno.land/p/nt/avl/v0.Node"
//                 },
//                 "Mut": true
//             }
//         }
//     ],
//     "ObjectInfo": {
//         "ID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:11",
//         "LastObjectSize": "703",
//         "ModTime": "0",
//         "OwnerID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:10",
//         "RefCount": "1"
//     }
// }
// c[0ffd45e074aa1b8df562907c95ad97526b7ca187:10](343)={
//     "ObjectInfo": {
//         "ID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:10",
//         "LastObjectSize": "343",
//         "ModTime": "0",
//         "OwnerID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:9",
//         "RefCount": "1"
//     },
//     "Value": {
//         "T": {
//             "@type": "/gno.RefType",
//             "ID": "gno.land/p/nt/avl/v0.Node"
//         },
//         "V": {
//             "@type": "/gno.RefValue",
//             "Hash": "700db988e9a20d7a55ce4d4c72cfe85f6741bf21",
//             "ObjectID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:11"
//         }
//     }
// }
// u[0ffd45e074aa1b8df562907c95ad97526b7ca187:8](5)=
//     @@ -17,11 +17,11 @@
//                  },
//                  "V": {
//                      "@type": "/gno.RefValue",
//     -                "Hash": "062ef4930d3d73adc234e5edae63af0f1eeafad6",
//                      "ObjectID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:9"
//                  }
//              },
//              {
//     +            "N": "AQAAAAAAAAA=",
//                  "T": {
//                      "@type": "/gno.PrimitiveType",
//                      "value": "32"
//     @@ -31,7 +31,7 @@
//          "ObjectInfo": {
//              "ID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:8",
//              "LastObjectSize": "449",
//     -        "ModTime": "0",
//     +        "ModTime": "9",
//              "OwnerID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:7",
//              "RefCount": "1"
//          }
// u[0ffd45e074aa1b8df562907c95ad97526b7ca187:9](133)=
//     @@ -6,15 +6,24 @@
//                      "Elt": {
//                          "@type": "/gno.RefType",
//                          "ID": "gno.land/p/nt/avl/v0.Node"
//     +                }
//     +            },
//     +            "V": {
//     +                "@type": "/gno.PointerValue",
//     +                "Base": {
//     +                    "@type": "/gno.RefValue",
//     +                    "Hash": "46f6423f0349b64ed2ddd09090af9abbe8bd6384",
//     +                    "ObjectID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:10"
//                      },
//     -                "Mut": true
//     +                "Index": "0",
//     +                "TV": null
//                  }
//              }
//          ],
//          "ObjectInfo": {
//              "ID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:9",
//              "LastObjectSize": "257",
//     -        "ModTime": "0",
//     +        "ModTime": "9",
//              "OwnerID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:8",
//              "RefCount": "1"
//          }
// u[0ffd45e074aa1b8df562907c95ad97526b7ca187:7](5)=
//     @@ -2,7 +2,7 @@
//          "ObjectInfo": {
//              "ID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:7",
//              "LastObjectSize": "343",
//     -        "ModTime": "0",
//     +        "ModTime": "14",
//              "OwnerID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:3",
//              "RefCount": "1"
//          },
//     @@ -13,7 +13,7 @@
//              },
//              "V": {
//                  "@type": "/gno.RefValue",
//     -            "Hash": "d84a14cfceab2ecc3a8cd9721bcee68cf81eee92",
//     +            "Hash": "8f12ee11a3ff77162613c17f85672856dee066ef",
//                  "ObjectID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:8"
//              }
//          }
// u[0ffd45e074aa1b8df562907c95ad97526b7ca187:3](0)=
//     @@ -2,7 +2,7 @@
//          "ObjectInfo": {
//              "ID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:3",
//              "LastObjectSize": "393",
//     -        "ModTime": "6",
//     +        "ModTime": "14",
//              "OwnerID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:2",
//              "RefCount": "1"
//          },
//     @@ -18,7 +18,7 @@
//                  "@type": "/gno.PointerValue",
//                  "Base": {
//                      "@type": "/gno.RefValue",
//     -                "Hash": "2a1baeb322679859715100f7e6e82673b006be86",
//     +                "Hash": "a102f2235d5d28db58bc2fde225162dea90abc07",
//                      "ObjectID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:7"
//                  },
//                  "Index": "0",
// u[0ffd45e074aa1b8df562907c95ad97526b7ca187:2](0)=
//     @@ -4,7 +4,7 @@
//              "ID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:2",
//              "IsEscaped": true,
//              "LastObjectSize": "680",
//     -        "ModTime": "9",
//     +        "ModTime": "14",
//              "RefCount": "2"
//          },
//          "Parent": null,
//     @@ -34,7 +34,7 @@
//                  },
//                  "V": {
//                      "@type": "/gno.RefValue",
//     -                "Hash": "4bf693cc5b1178091f9f99ae6aefd6303a00e8f3",
//     +                "Hash": "253598f14cb671983ff600f27a266f17888bfea9",
//                      "ObjectID": "0ffd45e074aa1b8df562907c95ad97526b7ca187:3"
//                  }
//              },
