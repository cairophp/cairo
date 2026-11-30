# Extension-level kit (not for merging)

Measures which level of `App::nonBlocking()` a PECL extension can take: no
entry, taking turns, `concurrent: true`. It is the Docker form of the kit
behind the docs page "Which level each extension can take".

    # from the repository root: Cairo's native image of this branch
    docker build -f Dockerfile.native --build-arg PHP_IMAGE="$(scripts/php-image.sh 8.5)" -t cairo-native:extkit .
    cd extkit
    docker compose up -d --build
    docker compose exec cairo php /kit/seed.php
    docker compose exec -d cairo php /kit/worker.php        # a few of these for gearman
    docker compose exec cairo /kit/run.sh memcached memcached
    docker compose exec cairo /kit/stress.sh memcached memcached
    docker compose down -v

Each line of output: total time, the longest time the one PHP thread stood
still, and whether every fiber got its own answer (`v<i>` for fiber i).
What a server sends arrives 0.3 s late (peers.py), except for ssh2, whose
command sleeps 0.3 s, and kafka, which waits 300 ms for a broker that is
not there.
