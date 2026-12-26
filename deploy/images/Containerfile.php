# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

# PHP for WordPress, Laravel and plain PHP sites. BASE is the official WordPress
# image of one PHP version, for Apache or for PHP-FPM.
ARG BASE
FROM docker.io/library/buildpack-deps:trixie AS dev
RUN mkdir -p /pq/include /pq/lib && cp -a /usr/include/postgresql/. /pq/include/ && cp -a /usr/lib/*-linux-gnu/libpq.so* /pq/lib/ \
 && mkdir /ssl && cp -a /usr/include/openssl /ssl/ && cp -a /usr/include/*-linux-gnu/openssl/. /ssl/openssl/

FROM ${BASE}
# many .htaccess files set headers
RUN if command -v a2enmod >/dev/null; then a2enmod -q headers; fi
COPY --from=docker.io/library/composer:2 /usr/bin/composer /usr/local/bin/composer
RUN docker-php-ext-install -j"$(nproc)" pdo_mysql pcntl >/dev/null
# the PostgreSQL and MongoDB extensions may be missing on a very old or a
# brand new PHP version; everything else still works there
COPY --from=dev /pq/ /usr/local/
RUN ldconfig && (docker-php-ext-configure pgsql --with-pgsql=/usr/local && docker-php-ext-configure pdo_pgsql --with-pdo-pgsql=/usr/local && docker-php-ext-install -j"$(nproc)" pgsql pdo_pgsql) >/dev/null 2>/tmp/pg.err && php -m | grep -q pdo_pgsql \
 || { tail -n 5 /tmp/pg.err; rm -f /usr/local/etc/php/conf.d/*pgsql.ini; echo "no PostgreSQL extension for this PHP version"; }
ARG MONGO=2.6.0
COPY --from=dev /ssl/ /tmp/ssl/
# headers from the build image, libraries from this one, both OpenSSL 3
RUN mkdir -p /tmp/m && cd /tmp/m && ln -s /usr/lib/*-linux-gnu/libssl.so.3 /tmp/ssl/libssl.so && ln -s /usr/lib/*-linux-gnu/libcrypto.so.3 /tmp/ssl/libcrypto.so \
 && printf 'Name: openssl\nDescription: openssl\nVersion: 3.0.0\nCflags: -I/tmp/ssl\nLibs: -L/tmp/ssl -lssl -lcrypto\n' | tee /tmp/ssl/openssl.pc /tmp/ssl/libssl.pc > /tmp/ssl/libcrypto.pc && export PKG_CONFIG_PATH=/tmp/ssl && (curl -fsSL --retry 3 "https://github.com/mongodb/mongo-php-driver/releases/download/$MONGO/mongodb-$MONGO.tgz" | tar xz --strip-components=1 \
 && phpize >/dev/null && ./configure --with-mongodb-ssl=openssl >/dev/null && make -j"$(nproc)" >/dev/null 2>&1 && make install >/dev/null && docker-php-ext-enable mongodb && php -m | grep -q mongodb) \
 || { rm -f /usr/local/etc/php/conf.d/*mongodb.ini; echo "no MongoDB extension for this PHP version"; }; rm -rf /tmp/m /tmp/ssl /tmp/pg.err
# for the Redis-type cache; without it, the PHP client that WordPress brings still works
ARG REDIS=6.3.0
RUN mkdir -p /tmp/r && cd /tmp/r && (curl -fsSL --retry 3 "https://github.com/phpredis/phpredis/archive/refs/tags/$REDIS.tar.gz" | tar xz --strip-components=1 \
 && phpize >/dev/null && ./configure >/dev/null && make -j"$(nproc)" >/dev/null 2>&1 && make install >/dev/null && docker-php-ext-enable redis && php -m | grep -q redis) \
 || { rm -f /usr/local/etc/php/conf.d/*redis.ini; echo "no Redis extension for this PHP version"; }; rm -rf /tmp/r
RUN COMPOSER_ALLOW_SUPERUSER=1 COMPOSER_HOME=/tmp/composer composer create-project --quiet --no-interaction --no-scripts --prefer-dist laravel/laravel /usr/src/laravel \
 && rm -rf /tmp/composer && chmod -R a+rX /usr/src/laravel
