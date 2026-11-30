# Cairo's native image with the PECL extensions under test.
ARG BASE=cairo-native:extkit
FROM ${BASE}
USER root
ADD --chmod=0755 https://github.com/mlocati/docker-php-extension-installer/releases/latest/download/install-php-extensions /usr/local/bin/
ARG EXTENSIONS="memcached redis mongodb amqp ssh2 gearman rdkafka"
RUN install-php-extensions ${EXTENSIONS}
USER cairo
ENTRYPOINT []
CMD ["sleep", "infinity"]
