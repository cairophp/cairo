# Cairo

[English](README.md) | **العربية**

> هذه ترجمة عربية لملف [README.md](README.md). إذا اختلف النصّان، فالنسخة الإنجليزية هي المرجع.

Cairo خادم تطبيقات PHP مكتوب بلغة Go. تُعرِّف خوادم HTTP و gRPC داخل PHP، ويتولّى Go تقديم الخدمة. يعمل كل طلب داخل Fiber خاصة به في PHP، وعندما تنتظر Fiber عملية إدخال أو إخراج تتوقف مؤقتًا بينما يشغّل خيطها بقية الطلبات، لذلك يستطيع خيط PHP واحد أن يحمل آلاف الطلبات في الوقت نفسه.

> الحالة: الإصدار v0.19.0. قد تتغيّر واجهة PHP قبل الإصدار 1.0. يوضح [الاستقرار](https://github.com/cairophp/docs/blob/main/stability.md) ما يمكن أن يغيّره أي إصدار، ويسرد [CHANGELOG.md](CHANGELOG.md) ما تغيّر. التوثيق متاح باللغة الإنجليزية في [cairophp.github.io/docs](https://cairophp.github.io/docs/)، ويتتبّع [كيف يعمل Cairo](https://cairophp.github.io/docs/how-cairo-works.html) طلبًا عبر العملية خطوة بخطوة. مستند التصميم: [Cairo: architecture and design proposal](https://claude.ai/artifact/PBihYMjib8P4eh56BboTPa)

```php
<?php // server.php
use Cairo\App;
use Cairo\Http\{Request, Response};
use function Cairo\{sleep, offload};

$app = new App();
$app->threads('auto');          // request threads; each runs many fibers
$app->offloadThreads('auto');   // CPU threads for Cairo\offload()

$http = $app->http(':8080');
$http->get('/hello/{name}', fn (Request $r) => Response::text("Hello {$r->param('name')}\n"));
$http->get('/slow', function (): Response {
    sleep(1);                    // only this fiber suspends
    return Response::json(['ok' => true]);
});
$http->get('/report', fn () => Response::json(offload('buildReport', 2026)));  // CPU work, other threads

$grpc = $app->grpc(':9000')->proto(__DIR__ . '/proto/helloworld.proto');
$grpc->service('helloworld.Greeter', Greeter::class);

return $app;
```

```sh
cairo serve server.php
cairo serve server.php --watch   # development: the new code is live when a file changes
```

الملف الثنائي نفسه هو سطر أوامر PHP، لذلك لا تحتاج الصورة إلى PHP ثانٍ لتشغيل `artisan` أو `bin/console` أو Composer ([سطر أوامر PHP](https://github.com/cairophp/docs/blob/main/cli.md)):

```sh
cairo php artisan migrate
```

## التثبيت

يُوزَّع Cairo كملف ثنائي ثابت (static binary) واحد لنظام Linux على amd64 و arm64، ويحتوي على PHP 8.6 و opcache والامتدادات مدمجةً فيه. لا يحتاج إلى أي شيء آخر وقت التشغيل، ولا حتى libc. يحتوي كل إصدار أيضًا على ملف ثنائي وصورة لـ PHP 8.3 و PHP 8.4 و PHP 8.5 (`cairo-php8.4-linux-amd64` و `ghcr.io/cairophp/cairo:0.19-php8.4`). يثبّت الأمر التالي آخر إصدار في `/usr/local/bin` بعد التحقق منه بالرجوع إلى ملف `SHA256SUMS` الخاص بالإصدار، وكذلك بالرجوع إلى شهادة الإثبات (attestation) الخاصة بالإصدار إذا وُجدت على الجهاز نسخة حديثة من GitHub CLI (`gh`). يجعل `CAIRO_REQUIRE_ATTESTATION=1` التحقق من شهادة الإثبات إلزاميًا، وسواء استُخدم هذا الخيار أم لا، يُرفض أي إصدار بعد 0.18.0 لا تظهر له شهادة إثبات:

```sh
curl -fsSL https://raw.githubusercontent.com/cairophp/cairo/main/install.sh | bash
```

أو خذ الملف الثنائي من [صفحة الإصدارات](https://github.com/cairophp/cairo/releases) بنفسك. داخل حاوية، وعلى macOS و Windows عبر Docker، استخدم [الصورة الرسمية](https://github.com/cairophp/docs/blob/main/docker.md):

```dockerfile
FROM ghcr.io/cairophp/cairo:0.19
COPY --chown=cairo:cairo . /app
```

```sh
docker build -t my-app . && docker run -p 8080:8080 my-app   # runs: cairo serve server.php
```

يعمل Cairo على Linux (amd64 و arm64)؛ راجع [المنصات المدعومة والقيود المعروفة](https://github.com/cairophp/docs/blob/main/install.md). لبناء البرنامج بنفسك، راجع [البناء](https://github.com/cairophp/docs/blob/main/building.md). ولإعداد بيئة التطوير و PHPStan، أضف [حزمة stubs](https://github.com/cairophp/docs/blob/main/ide.md).

## ما الذي يعمل عليه

- **تطبيق مكتوب لـ Cairo:** ملف `server.php` مثل المثال أعلاه، في وضع Fiber: كل طلب في Fiber خاصة به، مع `async()` والقنوات والمهل الزمنية و `offload()`.
- **Laravel:** [cairophp/laravel](https://github.com/cairophp/laravel)، وهو بيئة تشغيل فيها تطبيق واحد محمَّل لكل خيط وعالم (world) لكل طلب، أو [cairophp/laravel-octane](https://github.com/cairophp/octane)، وهو موصِّل لـ Laravel Octane.
- **Symfony:** [cairophp/symfony-runtime](https://github.com/cairophp/symfony-runtime) يقدّم المتحكم الأمامي (front controller) الخاص بالتطبيق.
- **تطبيقات PSR-15، والكود غير المتوافق مع Fiber:** [الوضع المعزول](https://github.com/cairophp/docs/blob/main/isolated-mode.md) يمنح كل طلب خيطًا خاصًا به طوال مدته.
- **WordPress وتطبيقات النصوص البرمجية الأخرى:** [الوضع الكلاسيكي](https://github.com/cairophp/docs/blob/main/classic.md) يشغّل طلب PHP لكل طلب HTTP، كما يفعل PHP-FPM، ويكفي تشغيل `cairo serve` على مجلد دون الحاجة إلى `server.php`.

دوال PHP المدمجة تنتظر دون أن تحجز خيطها (streams، و PDO مع MySQL و PostgreSQL، و curl، و `sleep()`)، وكذلك تفعل امتدادات C التي تم قياسها، بمجرد تحميلها ([الامتدادات وعمليات الانتظار الأخرى](https://github.com/cairophp/docs/blob/main/nonblocking.md)).

## التوثيق

التوثيق موجود في [cairophp/docs](https://github.com/cairophp/docs)، وكموقع على [cairophp.github.io/docs](https://cairophp.github.io/docs/)، وهو باللغة الإنجليزية:

- **الأدلة:** [ستة عشر درسًا](https://github.com/cairophp/docs/blob/main/guides/README.md) تبني خدمة خطوة بخطوة، من أول تطبيق حتى Laravel و Symfony و WordPress و gRPC وخادم في بيئة الإنتاج.
- **البداية:** [التثبيت](https://github.com/cairophp/docs/blob/main/install.md)، [Docker](https://github.com/cairophp/docs/blob/main/docker.md)، [إضافة امتدادات PHP](https://github.com/cairophp/docs/blob/main/extensions.md)، [سطر أوامر PHP](https://github.com/cairophp/docs/blob/main/cli.md)، [كيف يعمل](https://github.com/cairophp/docs/blob/main/how-it-works.md)، [الاستقرار](https://github.com/cairophp/docs/blob/main/stability.md)، [الترقية](https://github.com/cairophp/docs/blob/main/upgrading.md)
- **واجهة البرمجة:** [كل صنف ودالة](https://github.com/cairophp/docs/blob/main/api.md)، [سطر الأوامر](https://github.com/cairophp/docs/blob/main/command-line.md)
- **تقديم الخدمة:** [خادم HTTP](https://github.com/cairophp/docs/blob/main/http-server.md)، [HTTPS و HTTP/2](https://github.com/cairophp/docs/blob/main/https.md)، [gRPC](https://github.com/cairophp/docs/blob/main/grpc.md)، [الوسيط (middleware)](https://github.com/cairophp/docs/blob/main/middleware.md)، [ذاكرة التخزين المؤقت للاستجابات](https://github.com/cairophp/docs/blob/main/response-cache.md)، [الضغط](https://github.com/cairophp/docs/blob/main/compression.md)، [البث و Server-Sent Events](https://github.com/cairophp/docs/blob/main/streaming.md)، [WebSockets والمواضيع](https://github.com/cairophp/docs/blob/main/websockets.md)، [مركز Mercure](https://github.com/cairophp/docs/blob/main/mercure.md)، [TLS](https://github.com/cairophp/docs/blob/main/tls.md)
- **التزامن:** [الأوضاع الثلاثة](https://github.com/cairophp/docs/blob/main/modes.md)، [السياق والمهل الزمنية](https://github.com/cairophp/docs/blob/main/context.md)، [async و await و offload](https://github.com/cairophp/docs/blob/main/concurrency.md)، [حالة الطلب](https://github.com/cairophp/docs/blob/main/context-values.md)، [خطافات وقت التشغيل](https://github.com/cairophp/docs/blob/main/runtime-hooks.md)، [الامتدادات وعمليات الانتظار الأخرى](https://github.com/cairophp/docs/blob/main/nonblocking.md)، [العثور على الكود الذي يحجز الخيط](https://github.com/cairophp/docs/blob/main/blocking.md)
- **البيانات والإدخال والإخراج:** [MySQL و MariaDB](https://github.com/cairophp/docs/blob/main/mysql.md)، [PostgreSQL](https://github.com/cairophp/docs/blob/main/postgresql.md)، [تجمّعات الاتصالات](https://github.com/cairophp/docs/blob/main/pools.md)، [`Cairo\Net`](https://github.com/cairophp/docs/blob/main/net.md)
- **الكود الأصلي (native):** [الدوال الأصلية: كود Go يستدعيه PHP](https://github.com/cairophp/docs/blob/main/native-functions.md)، [المسارات الأصلية: مسارات HTTP يجيب عنها Go أو Rust](https://github.com/cairophp/docs/blob/main/native-routes.md)، [صيغة نقل البيانات بين Go و PHP](https://github.com/cairophp/docs/blob/main/wire-format.md)
- **تشغيل التطبيقات:** [الوضع المعزول](https://github.com/cairophp/docs/blob/main/isolated-mode.md)، [الوضع الكلاسيكي](https://github.com/cairophp/docs/blob/main/classic.md)، [PSR-15 و Symfony و Laravel](https://github.com/cairophp/docs/blob/main/frameworks.md)، [التوافق](https://github.com/cairophp/docs/blob/main/compatibility.md)، [إعادة تحميل الكود](https://github.com/cairophp/docs/blob/main/reload.md)، [الإشراف على الخيوط](https://github.com/cairophp/docs/blob/main/supervision.md)، [المقاييس وفحوص الصحة والتتبّع](https://github.com/cairophp/docs/blob/main/observability.md)
- **الأدوات:** [بيئة التطوير والتحليل الثابت](https://github.com/cairophp/docs/blob/main/ide.md)، [بناء Cairo وإعدادات PHP](https://github.com/cairophp/docs/blob/main/building.md)

يحتوي مجلد `examples/` على تطبيق قابل للتشغيل لكل ميزة.

## البناء

```sh
make static         # dist/cairo: one static binary, built in Docker
make php            # or natively: a ZTS PHP into /opt/php-zts, once
make build          # bin/cairo
make test
```

يشرح [دليل البناء](https://github.com/cairophp/docs/blob/main/building.md) التفاصيل والامتدادات وإعدادات PHP، ويحتوي [AGENTS.md](AGENTS.md) على إعداد الاختبارات.

## الترخيص

Cairo مرخّص بموجب [Apache License 2.0](LICENSE).

واجهة SAPI في Cairo مقتبسة من embed SAPI في PHP (ترخيص PHP 3.01)، وتستلهم FrankenPHP (ترخيص MIT) في بعض المواضع، ويحتوي `third_party/NOTICES` على نصَّي الترخيصين. ويتضمن الملف الثنائي الثابت أيضًا، عن طريق الربط (linking)، PHP وامتداداته والمكتبات التي تعتمد عليها، ولكل منها ترخيصه الخاص.

**الملف الثنائي يحتوي على [مركز Mercure](https://github.com/dunglas/mercure)، وهو مرخّص بموجب AGPL-3.0 وليس Apache-2.0.** وهو يقدّم `$http->mercure()`. وهذا يجعل الملف الثنائي `cairo` المبني بالطريقة الافتراضية، ومنه ملفات الإصدارات والصورة الرسمية، عملًا مدمجًا تنطبق عليه التزامات AGPL-3.0، ويوضح `third_party/NOTICES` ما يعنيه ذلك. الأمر `make build TAGS=nomercure` يبني ملفًا ثنائيًا بدون هذا المركز وبدون أي كود مرخّص بموجب AGPL.

## المساهمة

يصف [AGENTS.md](AGENTS.md) طريقة بناء Cairo واختباره وتغييره، للبشر ولوكلاء البرمجة على حد سواء. تمر التغييرات عبر طلبات السحب (pull requests) إلى `main`، ويُضاف سطر لكل تغيير إلى `CHANGELOG.md` تحت Unreleased. للإبلاغ عن مشكلة أمنية، راجع [SECURITY.md](SECURITY.md).

قياسات الأداء مقارنةً بـ PHP-FPM و FrankenPHP و RoadRunner و Swoole وغيرها، وسجل كل تغيير في الأداء مع أثره المقاس، موجودة في [cairophp/benchmarks](https://github.com/cairophp/benchmarks).

## البنية

```
cmd/cairo/            the binary (serve, php, gen, admin, version)
config/               cairo.yml: read and checked, for the runtime and the CLI
admin/                the admin API's types and client (the CLI's way to a running server)
codegen/              cairo gen: PHP classes and clients from .proto files (the CLI's too)
internal/core/        the core engine: embedded PHP (C bridge), PHP threads, the scheduler's loop, the queues between Go and PHP, the goroutines of Go operations, offload pool
internal/core/php/    the core's PHP side (embedded in the binary); runtime.php is what every PHP thread runs
internal/wire/        the binary format of what crosses between Go and the PHP threads
internal/spec/        the server declaration sent by server.php
internal/sapi/        the extensions next to the embedded PHP: runtime hooks, non-blocking waits, clients, diagnostics
internal/httpserver/  net/http server built from the declaration: routes, cache, compression, streams, WebSockets
internal/grpcserver/  grpc-go server, proto compilation, health, reflection
internal/pbwire/      a gRPC message between protobuf's bytes and PHP's array
internal/duplex/      the two ends of a stream as PHP has them (gRPC streams, streamed answers, WebSockets)
internal/middleware/  Go middleware declared from PHP (HTTP and gRPC)
internal/servertls/   certificates of a declared server: files, or ACME
internal/cachetag/    tags of cached responses, for Cairo\Cache::purge()
internal/telemetry/   metrics (Prometheus), traces (OpenTelemetry) and readiness, as server.php declared them
internal/mercurehub/  the Mercure hub of $http->mercure() (AGPL-3.0; left out with TAGS=nomercure)
internal/filewatch/   tells cairo serve --watch when the code of the app changes
php/                  the PHP side of the extensions, one file per concern (embedded in the binary)
examples/             a runnable app for each feature, which the end-to-end tests serve:
                      greeter (HTTP + gRPC), isolated, classic, frameworks, worlds, streaming,
                      websocket, mercure, compress, cache, pool, nonblocking, blocking, deadline,
                      supervise, reload, observability, https, cli and more

stubs/                Cairo's PHP API as stubs for IDEs (generated by scripts/stubs.php)
test/                 end-to-end tests
third_party/NOTICES   licenses of code Cairo adapts (PHP embed SAPI, FrankenPHP) and links in (the Mercure hub, AGPL-3.0)
AGENTS.md             how to build, test and change Cairo (CLAUDE.md points here)
install.sh            installs the release binary for this machine
Dockerfile.image      the official image, built from a release's binaries
Dockerfile.native     the native image, which loads extensions built with the PHP image's tools
SECURITY.md           how to report a vulnerability
CHANGELOG.md          what changed in each release
LICENSE, NOTICE       Apache-2.0
```
