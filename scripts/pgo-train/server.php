<?php

// The training app of PHP's profile (scripts/build-static.sh, PHP_PGO): what
// the counting binary serves while it counts which of PHP's code runs, and how
// often. It is code of this repository alone, with no package and no network,
// and does what the apps that Cairo serves do on each request: a router, a
// container that builds objects by reflection, middleware, events, templates
// with escaping, rows of SQLite hydrated into models with casts and magic
// accessors, collections, validation with regular expressions, dates, JSON,
// serialization and hashing. The trainer beside it (main.go) starts it and
// asks for each of its pages.

declare(strict_types=1);

namespace Train;

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;
use PDO;

final class Container
{
    /** @var array<class-string, object> */
    private array $made = [];
    /** @var array<class-string, \Closure> */
    private array $bound = [];

    public function bind(string $class, \Closure $factory): void
    {
        $this->bound[$class] = $factory;
    }

    /** @template T @param class-string<T> $class @return T */
    public function get(string $class): object
    {
        if (isset($this->made[$class])) {
            return $this->made[$class];
        }
        if (isset($this->bound[$class])) {
            return $this->made[$class] = ($this->bound[$class])($this);
        }
        $reflection = new \ReflectionClass($class);
        $args = [];
        foreach ($reflection->getConstructor()?->getParameters() ?? [] as $parameter) {
            $type = $parameter->getType();
            if ($type instanceof \ReflectionNamedType && !$type->isBuiltin()) {
                $args[] = $this->get($type->getName());
            } elseif ($parameter->isDefaultValueAvailable()) {
                $args[] = $parameter->getDefaultValue();
            } else {
                throw new \LogicException("cannot build {$class}: \${$parameter->getName()}");
            }
        }

        return $this->made[$class] = $reflection->newInstanceArgs($args);
    }
}

final class Events
{
    /** @var array<string, list<callable>> */
    private array $listeners = [];

    public function on(string $event, callable $listener): void
    {
        $this->listeners[$event][] = $listener;
    }

    /**
     * @param list<mixed> $payload
     * @return list<mixed>
     */
    public function emit(string $event, array $payload = []): array
    {
        $results = [];
        foreach ($this->listeners[$event] ?? [] as $listener) {
            $results[] = $listener(...$payload);
        }

        return $results;
    }
}

final class Router
{
    /** @var list<array{string, string, list<string>, callable}> */
    private array $routes = [];

    public function add(string $method, string $pattern, callable $handler): void
    {
        $names = [];
        $regex = preg_replace_callback('/\{(\w+)\}/', function (array $m) use (&$names): string {
            $names[] = $m[1];

            return '([^/]+)';
        }, $pattern);
        $this->routes[] = [$method, '#^' . $regex . '$#', $names, $handler];
    }

    /** @return array{callable, array<string, string>}|null */
    public function match(string $method, string $path): ?array
    {
        foreach ($this->routes as [$m, $regex, $names, $handler]) {
            if ($m === $method && preg_match($regex, $path, $found)) {
                return [$handler, array_combine($names, array_slice($found, 1)) ?: []];
            }
        }

        return null;
    }
}

final class View
{
    /** @var array<string, \Closure> */
    private array $compiled = [];

    /** @param array<string, mixed> $data */
    public function render(string $template, array $data): string
    {
        $render = $this->compiled[$template] ??= $this->compile($template);
        ob_start();
        try {
            $render($data);

            return (string) ob_get_contents();
        } finally {
            ob_end_clean();
        }
    }

    private function compile(string $template): \Closure
    {
        $parts = preg_split('/(\{\{.*?\}\}|\{%.*?%\})/', $template, -1, PREG_SPLIT_DELIM_CAPTURE);

        return function (array $data) use ($parts): void {
            $this->run($parts, 0, count($parts), $data);
        };
    }

    /**
     * @param list<string> $parts
     * @param array<string, mixed> $data
     */
    private function run(array $parts, int $from, int $to, array $data): void
    {
        for ($i = $from; $i < $to; $i++) {
            $part = $parts[$i];
            if (str_starts_with($part, '{{')) {
                echo htmlspecialchars((string) $this->value(trim(substr($part, 2, -2)), $data), ENT_QUOTES | ENT_SUBSTITUTE, 'UTF-8');
            } elseif (preg_match('/^\{%\s*for (\w+) in (\w+)\s*%\}$/', $part, $m)) {
                $end = $this->closing($parts, $i);
                foreach ($data[$m[2]] ?? [] as $index => $item) {
                    $this->run($parts, $i + 1, $end, [$m[1] => $item, 'loop' => ['index' => $index + 1]] + $data);
                }
                $i = $end;
            } else {
                echo $part;
            }
        }
    }

    /** @param list<string> $parts */
    private function closing(array $parts, int $at): int
    {
        $depth = 0;
        for ($i = $at; $i < count($parts); $i++) {
            if (str_starts_with($parts[$i], '{% for')) {
                $depth++;
            } elseif (str_starts_with($parts[$i], '{% endfor')) {
                if (--$depth === 0) {
                    return $i;
                }
            }
        }
        throw new \LogicException('no endfor');
    }

    /** @param array<string, mixed> $data */
    private function value(string $path, array $data): mixed
    {
        [$expression, $filter] = array_pad(explode('|', $path, 2), 2, null);
        $value = $data;
        foreach (explode('.', trim($expression)) as $key) {
            $value = is_array($value) ? ($value[$key] ?? null) : $value?->{$key};
        }

        return match (trim((string) $filter)) {
            'upper' => mb_strtoupper((string) $value),
            'date' => $value instanceof \DateTimeInterface ? $value->format('j M Y, H:i') : (string) $value,
            'money' => number_format((float) $value, 2),
            '' => $value,
        };
    }
}

abstract class Model implements \JsonSerializable
{
    /** @var array<string, string> */
    protected const CASTS = [];

    /** @param array<string, mixed> $attributes */
    public function __construct(private array $attributes)
    {
    }

    public function __get(string $name): mixed
    {
        $value = $this->attributes[$name] ?? null;

        return match (static::CASTS[$name] ?? null) {
            'int' => (int) $value,
            'float' => (float) $value,
            'bool' => (bool) $value,
            'date' => $value === null ? null : new \DateTimeImmutable((string) $value),
            'json' => json_decode((string) $value, true, flags: JSON_THROW_ON_ERROR),
            default => $value,
        };
    }

    public function __isset(string $name): bool
    {
        return isset($this->attributes[$name]);
    }

    /** @return array<string, mixed> */
    public function jsonSerialize(): array
    {
        $out = [];
        foreach (array_keys($this->attributes) as $key) {
            $value = $this->__get($key);
            $out[$key] = $value instanceof \DateTimeInterface ? $value->format(DATE_ATOM) : $value;
        }

        return $out;
    }
}

/**
 * @property int $id
 * @property string $name
 * @property float $price
 * @property int $stock
 * @property bool $active
 * @property list<string> $tags
 * @property \DateTimeImmutable $created_at
 */
final class Product extends Model
{
    protected const CASTS = ['id' => 'int', 'price' => 'float', 'stock' => 'int', 'active' => 'bool', 'tags' => 'json', 'created_at' => 'date'];
}

final class Store
{
    private PDO $db;

    public function __construct()
    {
        $this->db = new PDO('sqlite::memory:', options: [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
        $this->db->exec('CREATE TABLE products (id INTEGER PRIMARY KEY, name TEXT, price REAL, stock INTEGER, active INTEGER, tags TEXT, created_at TEXT)');
        $insert = $this->db->prepare('INSERT INTO products (name, price, stock, active, tags, created_at) VALUES (?, ?, ?, ?, ?, ?)');
        $this->db->beginTransaction();
        for ($i = 1; $i <= 500; $i++) {
            $insert->execute(["Product {$i} \u{2014} " . str_repeat('x', $i % 17), $i * 1.25, $i % 40, $i % 3 !== 0 ? 1 : 0,
                json_encode(['t' . ($i % 7), 't' . ($i % 11)]), gmdate('Y-m-d H:i:s', 1_700_000_000 + $i * 3600)]);
        }
        $this->db->commit();
    }

    /** @return list<Product> */
    public function products(int $limit, int $offset, ?string $tag = null): array
    {
        $statement = $this->db->prepare('SELECT * FROM products WHERE active = 1 AND (:tag IS NULL OR tags LIKE :like) ORDER BY id DESC LIMIT :limit OFFSET :offset');
        $statement->bindValue(':tag', $tag);
        $statement->bindValue(':like', '%"' . $tag . '"%');
        $statement->bindValue(':limit', $limit, PDO::PARAM_INT);
        $statement->bindValue(':offset', $offset, PDO::PARAM_INT);
        $statement->execute();

        return array_map(fn (array $row): Product => new Product($row), $statement->fetchAll(PDO::FETCH_ASSOC));
    }
}

final class Validator
{
    private const RULES = [
        'email' => '/^[^@\s]+@[^@\s]+\.[a-z]{2,}$/i',
        'slug' => '/^[a-z0-9]+(?:-[a-z0-9]+)*$/',
        'phone' => '/^\+?[0-9 ()-]{7,20}$/',
    ];

    /**
     * @param array<string, mixed> $input
     * @param array<string, string> $rules
     * @return array<string, string>
     */
    public function check(array $input, array $rules): array
    {
        $errors = [];
        foreach ($rules as $field => $spec) {
            $value = $input[$field] ?? null;
            foreach (explode('|', $spec) as $rule) {
                [$name, $argument] = array_pad(explode(':', $rule, 2), 2, null);
                $failed = match ($name) {
                    'required' => $value === null || trim((string) $value) === '',
                    'min' => mb_strlen((string) $value) < (int) $argument,
                    'max' => mb_strlen((string) $value) > (int) $argument,
                    'int' => filter_var($value, FILTER_VALIDATE_INT) === false,
                    default => !preg_match(self::RULES[$name], (string) $value),
                };
                if ($failed) {
                    $errors[$field] = sprintf('The %s field fails %s.', str_replace('_', ' ', $field), $name);
                    break;
                }
            }
        }

        return $errors;
    }
}

const LAYOUT = <<<'HTML'
<!doctype html><html><head><title>{{ title }}</title></head><body><h1>{{ title|upper }}</h1>
<table>{% for product in products %}<tr class="row-{{ loop.index }}"><td>{{ product.id }}</td><td>{{ product.name }}</td>
<td>{{ product.price|money }}</td><td>{{ product.created_at|date }}</td></tr>{% endfor %}</table>
<footer>{{ footer }}</footer></body></html>
HTML;

$container = new Container();
$container->bind(Store::class, fn (): Store => new Store());
$events = $container->get(Events::class);
$events->on('served', fn (string $route, int $bytes): string => hash('xxh3', $route . $bytes));
$events->on('served', fn (string $route, int $bytes): int => strlen($route) + $bytes);

$router = new Router();
$router->add('GET', '/hello', fn (): string => 'Hello World');
$router->add('GET', '/products', function (Container $c, array $query): string {
    $page = max(1, (int) ($query['page'] ?? 1));
    $products = $c->get(Store::class)->products(20, ($page - 1) * 20, $query['tag'] ?? null);

    return $c->get(View::class)->render(LAYOUT, ['title' => "Products, page {$page}", 'products' => $products,
        'footer' => sprintf('%d products, %s', count($products), (new \DateTimeImmutable('@1700000000'))->format(DATE_RFC2822))]);
});
$router->add('GET', '/api/products/{tag}', function (Container $c, array $query, string $tag): string {
    $products = $c->get(Store::class)->products(50, 0, $tag);
    usort($products, fn (Product $a, Product $b): int => [$b->stock, $a->price] <=> [$a->stock, $b->price]);
    $summary = array_reduce($products, fn (array $s, Product $p): array => ['count' => $s['count'] + 1, 'value' => $s['value'] + $p->price * $p->stock], ['count' => 0, 'value' => 0.0]);
    $byTag = [];
    foreach ($products as $product) {
        foreach ($product->tags as $t) {
            $byTag[$t][] = $product->id;
        }
    }
    ksort($byTag);

    return json_encode(['data' => $products, 'summary' => $summary, 'tags' => $byTag], JSON_THROW_ON_ERROR | JSON_UNESCAPED_UNICODE);
});
$router->add('GET', '/form', function (Container $c, array $query): string {
    $input = $query + ['email' => 'someone@example.com', 'slug' => 'a-good-slug', 'phone' => '+1 (555) 010-9999', 'age' => '42', 'name' => 'Ada Lovelace'];
    $errors = $c->get(Validator::class)->check($input, ['email' => 'required|email', 'slug' => 'required|slug|max:40', 'phone' => 'phone',
        'age' => 'required|int', 'name' => 'required|min:3|max:80']);
    $token = base64_encode(hash_hmac('sha256', serialize($input), 'training key', true));
    // What the app itself serialized a line above, never a request's bytes.
    $restored = unserialize(serialize(['input' => $input, 'errors' => $errors, 'at' => new \DateTimeImmutable('2026-01-01 12:00:00')]));

    return json_encode(['ok' => $errors === [], 'errors' => $errors, 'token' => $token, 'restored' => count($restored['input'])], JSON_THROW_ON_ERROR);
});
$router->add('GET', '/text', function (Container $c, array $query): string {
    $words = str_word_count(str_repeat('The quick brown fox jumps over the lazy dog while the cat watches. ', 40), 1);
    $counts = array_count_values(array_map('strtolower', $words));
    arsort($counts);
    $slugs = array_map(fn (string $w): string => trim(preg_replace('/[^a-z0-9]+/', '-', mb_strtolower(\Normalizer::normalize($w, \Normalizer::FORM_D) ?: $w)), '-'), array_keys($counts));
    $out = [];
    foreach (array_slice($counts, 0, 5, true) as $word => $n) {
        $out[] = sprintf('%-8s %3d %s', ucfirst($word), $n, str_pad('', $n, '*'));
    }

    return implode("\n", $out) . "\n" . implode(',', $slugs) . "\n" . wordwrap(implode(' ', $words), 72, "\n", true);
});
$router->add('GET', '/error', function (): string {
    try {
        throw new \DomainException('expected', 7);
    } catch (\DomainException $e) {
        return get_class($e) . ':' . $e->getCode() . ':' . count($e->getTrace());
    }
});

// Middleware on an answer of its own (status, headers, body), made into
// Cairo's Response at the end.
$pipeline = [
    function (array $request, \Closure $next): array {
        $answer = $next($request);
        $answer[1]['X-Frame-Options'] = 'DENY';

        return $answer;
    },
    function (array $request, \Closure $next): array {
        $started = hrtime(true);
        $answer = $next($request);
        $answer[1]['Server-Timing'] = sprintf('app;dur=%.3f', (hrtime(true) - $started) / 1e6);

        return $answer;
    },
];

$handle = function (Request $request) use ($router, $container, $events, $pipeline): Response {
    parse_str($request->event()['query'] ?? '', $query);
    $core = function (array $request) use ($router, $container, $events): array {
        $found = $router->match($request['method'], $request['path']);
        if ($found === null) {
            return [404, [], 'not found'];
        }
        [$handler, $params] = $found;
        $body = $handler($container, $request['query'], ...array_values($params));
        $events->emit('served', [$request['path'], strlen($body)]);

        return [200, ['Content-Type' => str_starts_with($body, '{') ? 'application/json' : 'text/html; charset=utf-8'], $body];
    };
    $next = array_reduce(array_reverse($pipeline), fn (\Closure $next, callable $layer): \Closure => fn (array $r): array => $layer($r, $next), $core);
    [$status, $headers, $body] = $next(['method' => $request->method(), 'path' => $request->path(), 'query' => $query]);

    return new Response($status, $headers, $body);
};

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: '127.0.0.1:8590');
foreach (['/hello', '/products', '/api/products/{tag}', '/form', '/text', '/error'] as $path) {
    $http->get($path, $handle);
}

return $app;
