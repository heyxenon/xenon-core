# Third-party notices

## Included in this repository

| What | Where | Licence |
|---|---|---|
| Fluent System Icons (Microsoft) | `common/icons`, licence in `common/icons/LICENSE` | MIT |
| Inter font | `common/fonts`, licence in `common/fonts/OFL.txt` | SIL OFL 1.1 |
| sherpa-onnx C API header | `libxenon/third_party/sherpa-onnx`, licence in its `LICENSE` | Apache-2.0 |

## Built and shipped with the apps

| What | Where it comes from | Licence |
|---|---|---|
| llama.cpp (`llama-server`) | `llama/build.sh`, pinned release plus the patches in `llama/patches` | MIT |
| sherpa-onnx 2.0.3 (`sherpa-onnx-c-api`), with the kaldi-native-fbank, kaldi-decoder, kaldi-hmm-gmm, kaldi-native-io, kaldifst, OpenFst and simple-sentencepiece code it links in | `hearing/build.sh`, from sherpa-onnx's release, or built from its source for iPhone | Apache-2.0 |
| ONNX Runtime 1.28.2, with the third-party code its [ThirdPartyNotices.txt](https://github.com/microsoft/onnxruntime/blob/v1.28.2/ThirdPartyNotices.txt) lists | `hearing/build.sh`, with sherpa-onnx | MIT |

## Downloaded at run time

Models and voices xenon downloads from Hugging Face when a feature that needs them is turned on. They are not part of the apps.

| Model | Source | Licence | Credit |
|---|---|---|---|
| Qwen3.5 0.8B, Qwen3.5 4B, Qwen4 35B-A3B | `unsloth/*-GGUF`, quantised by Unsloth from `Qwen/*` | Apache-2.0 | Qwen, by Alibaba Cloud |
| Qwen3-VL 2B, Qwen3-VL 8B | `Qwen/Qwen3-VL-*-Instruct-GGUF` | Apache-2.0 | Qwen, by Alibaba Cloud |
| Silero VAD v5 | `csukuangfj/vad`, from `snakers4/silero-vad` | MIT | Silero Team |
| Moonshine base and tiny, English | `csukuangfj2/sherpa-onnx-moonshine-*-en-quantized-2026-02-27` | MIT | Moonshine, by Useful Sensors (Moonshine AI) |
| xenon-wake | `FrozenWolf/xenon-wake` | CC BY-SA 4.0 | Trained on The People's Speech and Multilingual Spoken Words (MLCommons), LibriSpeech and MUSAN |
| WeSpeaker ResNet34-LM | `csukuangfj/speaker-embedding-models`, from `Wespeaker/wespeaker-voxceleb-resnet34-LM` | CC BY 4.0 | WeSpeaker, trained on VoxCeleb |
| Pocket TTS and its voices | `FrozenWolf/xenon-voices`, from `kyutai/pocket-tts` | CC BY 4.0 | Pocket TTS by Kyutai; the alba voice by Alba MacKenna, through Kyutai; the azelma, eponine and fantine voices from the VCTK corpus (CSTR, University of Edinburgh) |

Kyutai's use policy also applies to Pocket TTS: no impersonating or cloning a voice without explicit and lawful consent, and no presenting its audio as a genuine recording of a real person.

## Go modules

From `libxenon/go.mod` (and `common/generate/go.mod`, which needs only `golang.org/x/image`). Licences read from each module's licence file.

| Module | Version | Licence |
|---|---|---|
| 9fans.net/go | v0.0.8-0.20250307142834-96bdba94b63f | MIT |
| charm.land/catwalk/v3 | v3.3.1 | MIT |
| cloud.google.com/go | v0.123.0 | Apache-2.0 |
| cloud.google.com/go/auth | v0.24.4 | Apache-2.0 |
| cloud.google.com/go/auth/oauth2adapt | v0.3.1 | Apache-2.0 |
| cloud.google.com/go/compute/metadata | v0.10.0 | Apache-2.0 |
| filippo.io/edwards25519 | v1.2.0 | BSD-3-Clause |
| github.com/BurntSushi/toml | v1.6.0 | MIT |
| github.com/Eyevinn/hi264 | v0.12.3 | MIT |
| github.com/Eyevinn/mp4ff | v0.62.0 | MIT |
| github.com/adhocore/gronx | v1.20.12 | MIT |
| github.com/akutz/memconn | v0.1.0 | Apache-2.0 |
| github.com/alexbrainman/sspi | v0.0.0-20250919150558-7d374ff0d59e | BSD-3-Clause |
| github.com/anmitsu/go-shlex | v0.0.0-20200514113438-38f4b401e2be | MIT |
| github.com/anthropics/anthropic-sdk-go | v1.84.0 | MIT |
| github.com/aws/aws-sdk-go-v2 | v1.48.0 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream | v1.7.27 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/config | v1.33.18 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/credentials | v1.21.0 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/feature/ec2/imds | v1.20.9 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/internal/configsources | v1.5.12 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 | v2.8.12 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/internal/v4a | v1.5.12 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding | v1.13.25 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/service/internal/presigned-url | v1.14.12 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/service/signin | v1.13.1 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/service/ssm | v1.77.0 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/service/sso | v1.39.5 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/service/ssooidc | v1.44.5 | Apache-2.0 |
| github.com/aws/aws-sdk-go-v2/service/sts | v1.52.0 | Apache-2.0 |
| github.com/aws/smithy-go | v1.28.9 | Apache-2.0 |
| github.com/axiomhq/hyperloglog | v0.2.6 | MIT |
| github.com/bahlo/generic-list-go | v0.2.0 | BSD-3-Clause |
| github.com/benbjohnson/immutable | v0.4.3 | MIT |
| github.com/bradfitz/reco | v0.0.0-20260929154613-b883fbd17e3f | BSD-3-Clause |
| github.com/buger/jsonparser | v1.1.2 | MIT |
| github.com/cespare/xxhash/v2 | v2.3.0 | MIT |
| github.com/charmbracelet/x/etag | v0.2.0 | MIT |
| github.com/coder/websocket | v1.8.15 | ISC |
| github.com/coreos/go-iptables | v0.8.0 | Apache-2.0 |
| github.com/creachadair/msync | v0.10.1 | BSD-3-Clause |
| github.com/creack/pty | v1.1.24 | MIT |
| github.com/danieljoos/wincred | v1.2.3 | MIT |
| github.com/dblohm7/wingoes | v0.0.0-20260526185140-fb298caac7ca | BSD-3-Clause |
| github.com/dgryski/go-metro | v0.0.0-20250106013310-edb8663e5e33 | MIT |
| github.com/digitalocean/go-smbios | v0.0.0-20180907143718-390a4f403a8e | Apache-2.0 |
| github.com/djherbis/times | v1.6.0 | MIT |
| github.com/dlclark/regexp2/v2 | v2.11.0 | MIT |
| github.com/dop251/goja | v0.0.0-20261105002551-2413f2132ac8 | MIT |
| github.com/dustin/go-humanize | v1.1.0 | MIT |
| github.com/envoyproxy/go-control-plane/envoy | v1.40.0 | Apache-2.0 |
| github.com/felixge/httpsnoop | v1.1.0 | MIT |
| github.com/fxamacker/cbor/v2 | v2.9.3 | MIT |
| github.com/gaissmai/bart | v0.29.0 | MIT |
| github.com/go-json-experiment/json | v0.0.0-20260820222146-c27c302e5fc3 | BSD-3-Clause |
| github.com/go-logr/logr | v1.4.4 | Apache-2.0 |
| github.com/go-logr/stdr | v1.2.2 | Apache-2.0 |
| github.com/go-ole/go-ole | v1.3.0 | MIT |
| github.com/go-sourcemap/sourcemap | v2.1.3+incompatible | BSD-2-Clause |
| github.com/go4org/hashtriemap | v0.0.0-20260925222741-44e5305f85d9 | BSD-3-Clause |
| github.com/go4org/plan9netshell | v0.0.0-20250324183649-788daa080737 | NOFILE |
| github.com/godbus/dbus/v5 | v5.2.2 | BSD-2-Clause |
| github.com/golang/groupcache | v0.0.0-20241129210726-2c02b8208cf8 | Apache-2.0 |
| github.com/google/btree | v1.1.3 | Apache-2.0 |
| github.com/google/go-cmp | v0.7.0 | BSD-3-Clause |
| github.com/google/go-tpm | v0.9.8 | Apache-2.0 |
| github.com/google/jsonschema-go | v0.4.3 | MIT |
| github.com/google/nftables | v0.3.0 | Apache-2.0 |
| github.com/google/pprof | v0.0.0-20230207041349-798e818bf904 | Apache-2.0 |
| github.com/google/s2a-go | v0.1.11 | Apache-2.0 |
| github.com/google/safehtml | v0.1.0 | BSD-3-Clause |
| github.com/google/uuid | v1.6.0 | BSD-3-Clause |
| github.com/googleapis/enterprise-certificate-proxy | v0.3.25 | Apache-2.0 |
| github.com/googleapis/gax-go/v2 | v2.27.0 | BSD-3-Clause |
| github.com/gorilla/websocket | v1.5.4-0.20250319132907-e064f32e3674 | BSD-2-Clause |
| github.com/hdevalence/ed25519consensus | v0.2.0 | BSD-3-Clause |
| github.com/huin/goupnp | v1.3.0 | BSD-2-Clause |
| github.com/illarion/gonotify/v3 | v3.0.2 | MIT |
| github.com/insomniacslk/dhcp | v0.0.0-20260901064844-234b97448fae | BSD-3-Clause |
| github.com/invopop/jsonschema | v0.14.0 | MIT |
| github.com/jellydator/ttlcache/v3 | v3.4.1 | MIT |
| github.com/jinzhu/inflection | v1.0.0 | MIT |
| github.com/jinzhu/now | v1.1.5 | MIT |
| github.com/jsimonetti/rtnetlink | v1.4.2 | MIT |
| github.com/kamstrup/intmap | v0.5.2 | BSD-2-Clause |
| github.com/klauspost/compress | v1.20.4 | Apache-2.0 |
| github.com/kortschak/wol | v0.0.0-20200729010619-da482cc4850a | BSD-3-Clause |
| github.com/kr/fs | v0.1.0 | BSD-3-Clause |
| github.com/mdlayher/genetlink | v1.4.0 | MIT |
| github.com/mdlayher/netlink | v1.11.2 | MIT |
| github.com/mdlayher/sdnotify | v1.0.0 | MIT |
| github.com/mdlayher/socket | v0.7.0 | MIT |
| github.com/mitchellh/go-ps | v1.0.0 | MIT |
| github.com/modelcontextprotocol/go-sdk | v1.8.0 | Apache-2.0 |
| github.com/ncruces/go-sqlite3 | v0.34.0 | MIT |
| github.com/ncruces/go-sqlite3-wasm/v2 | v2.1.35300 | MIT |
| github.com/ncruces/go-sqlite3/gormlite | v0.34.0 | MIT |
| github.com/ncruces/julianday | v1.0.0 | MIT |
| github.com/openai/openai-go/v3 | v3.91.1 | Apache-2.0 |
| github.com/pb33f/ordered-map/v2 | v2.3.1 | Apache-2.0 |
| github.com/pierrec/lz4/v4 | v4.1.26 | BSD-3-Clause |
| github.com/pion/datachannel | v1.6.4 | MIT |
| github.com/pion/dtls/v3 | v3.1.16 | MIT |
| github.com/pion/ice/v4 | v4.4.9 | MIT |
| github.com/pion/interceptor | v0.1.51 | MIT |
| github.com/pion/logging | v0.2.4 | MIT |
| github.com/pion/mdns/v2 | v2.2.2 | MIT |
| github.com/pion/randutil | v0.1.0 | MIT |
| github.com/pion/rtcp | v1.2.20 | MIT |
| github.com/pion/rtp | v1.10.6 | MIT |
| github.com/pion/sctp | v1.12.1 | MIT |
| github.com/pion/sdp/v3 | v3.0.20 | MIT |
| github.com/pion/srtp/v3 | v3.1.3 | MIT |
| github.com/pion/stun/v4 | v4.0.1 | MIT |
| github.com/pion/transport/v5 | v5.1.5 | MIT |
| github.com/pion/turn/v5 | v5.1.3 | MIT |
| github.com/pion/webrtc/v4 | v4.2.29 | MIT |
| github.com/pires/go-proxyproto | v0.15.0 | Apache-2.0 |
| github.com/pkg/sftp | v1.13.11 | BSD-2-Clause |
| github.com/prometheus/common | v0.74.0 | Apache-2.0 |
| github.com/safchain/ethtool | v0.7.0 | Apache-2.0 |
| github.com/segmentio/asm | v1.2.1 | MIT |
| github.com/segmentio/encoding | v0.5.4 | MIT |
| github.com/standard-webhooks/standard-webhooks/libraries | v0.0.1 | MIT |
| github.com/tailscale/certstore | v0.1.1-0.20260409135935-3638fb84b77d | MIT |
| github.com/tailscale/gliderssh | v0.3.4-0.20261026144310-31f7cf365d3a | BSD-3-Clause |
| github.com/tailscale/go-winio | v0.0.0-20231025203758-c4f33415bf55 | MIT |
| github.com/tailscale/hujson | v0.0.0-20260727124030-b80ff77dac4f | BSD-3-Clause |
| github.com/tailscale/netlink | v1.1.1-0.20240822203006-4d49adab4de7 | Apache-2.0 |
| github.com/tailscale/peercred | v0.0.0-20250107143737-35a0c7bd7edc | BSD-3-Clause |
| github.com/tailscale/web-client-prebuilt | v0.0.0-20260917222731-e0ed2d0d0fea | BSD-3-Clause |
| github.com/tailscale/wf | v0.0.0-20240214030419-6fbb0a674ee6 | BSD-3-Clause |
| github.com/tailscale/wireguard-go | v0.0.0-20260928213032-417aef361226 | MIT |
| github.com/tailscale/xnet | v0.0.0-20240729143630-8497ac4dab2e | BSD-3-Clause |
| github.com/tidwall/gjson | v1.19.0 | MIT |
| github.com/tidwall/match | v1.2.0 | MIT |
| github.com/tidwall/pretty | v1.2.1 | MIT |
| github.com/tidwall/sjson | v1.2.5 | MIT |
| github.com/u-root/u-root | v0.16.0 | BSD-3-Clause |
| github.com/u-root/uio | v0.0.0-20240224005618-d2acac8f3701 | BSD-3-Clause |
| github.com/vishvananda/netns | v0.0.5 | Apache-2.0 |
| github.com/wlynxg/anet | v0.0.5 | BSD-3-Clause |
| github.com/x448/float16 | v0.8.4 | MIT |
| github.com/yosida95/uritemplate/v3 | v3.0.2 | BSD-3-Clause |
| github.com/zalando/go-keyring | v0.2.8 | MIT |
| go.opentelemetry.io/auto/sdk | v1.2.1 | Apache-2.0 |
| go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc | v0.72.0 | Apache-2.0 |
| go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp | v0.72.0 | Apache-2.0 |
| go.opentelemetry.io/otel | v1.47.0 | Apache-2.0 |
| go.opentelemetry.io/otel/log | v1.47.0 | Apache-2.0 |
| go.opentelemetry.io/otel/metric | v1.47.0 | Apache-2.0 |
| go.opentelemetry.io/otel/trace | v1.47.0 | Apache-2.0 |
| go.yaml.in/yaml/v3 | v3.0.6 | Apache-2.0 |
| go.yaml.in/yaml/v4 | v4.0.0-rc.2 | Apache-2.0 |
| go4.org/mem | v0.0.0-20240501181205-ae6ca9944745 | Apache-2.0 |
| go4.org/netipx | v0.0.0-20260823151212-3075585bcbeb | BSD-3-Clause |
| golang.org/x/crypto | v0.59.0 | BSD-3-Clause |
| golang.org/x/exp | v0.0.0-20261014143641-f0251eb4aa3e | BSD-3-Clause |
| golang.org/x/exp/typeparams | v0.0.0-20260811152304-ee035b5b010f | BSD-3-Clause |
| golang.org/x/image | v0.48.0 | BSD-3-Clause |
| golang.org/x/mobile | v0.0.0-20261117202452-47699113848a | BSD-3-Clause |
| golang.org/x/mod | v0.43.0 | BSD-3-Clause |
| golang.org/x/net | v0.63.0 | BSD-3-Clause |
| golang.org/x/oauth2 | v0.38.0 | BSD-3-Clause |
| golang.org/x/sync | v0.25.0 | BSD-3-Clause |
| golang.org/x/sys | v0.50.0 | BSD-3-Clause |
| golang.org/x/term | v0.48.0 | BSD-3-Clause |
| golang.org/x/text | v0.44.0 | BSD-3-Clause |
| golang.org/x/time | v0.16.0 | BSD-3-Clause |
| golang.org/x/tools | v0.53.0 | BSD-3-Clause |
| golang.zx2c4.com/wintun | v0.0.0-20230126152724-0fa3db229ce2 | MIT |
| golang.zx2c4.com/wireguard/windows | v1.0.1 | MIT |
| google.golang.org/adk/v2 | v2.8.0 | Apache-2.0 |
| google.golang.org/api | v0.313.0 | BSD-3-Clause |
| google.golang.org/genai | v1.77.0 | Apache-2.0 |
| google.golang.org/genproto | v0.0.0-20261110000943-09e21b237f2c | Apache-2.0 |
| google.golang.org/genproto/googleapis/api | v0.0.0-20261110000943-09e21b237f2c | Apache-2.0 |
| google.golang.org/genproto/googleapis/rpc | v0.0.0-20261110000943-09e21b237f2c | Apache-2.0 |
| google.golang.org/grpc | v1.85.0 | Apache-2.0 |
| google.golang.org/protobuf | v1.36.12 | BSD-3-Clause |
| gopkg.in/yaml.v3 | v3.0.1 | Apache-2.0 |
| gorm.io/gorm | v1.31.2 | MIT |
| gvisor.dev/gvisor | v0.0.0-20260915211658-a6f909f08a72 | Apache-2.0 |
| honnef.co/go/tools | v0.8.2 | MIT |
| rsc.io/omap | v1.2.0 | BSD-3-Clause |
| rsc.io/ordered | v1.1.1 | BSD-3-Clause |
| tailscale.com | v1.104.4 | BSD-3-Clause |

The module `github.com/go4org/plan9netshell` ships no licence file; it is an indirect dependency of `tailscale.com`.
