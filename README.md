# DeDDoS
A lightweight cache proxy designed to withstand DDoS. Useful for blogs, wikis, small news sites and other low budget content websites.

This program is intended to solve the limitations of cloudflare's DDoS protection, e.g., caching rules are hard to configure, can't selectively turn off under-attack mode (impacts SEO), and attack traffic sometimes leaks through anyway. DeDDoS should provide a simpler solution to heavy traffic for small websites and gives you more control.

## Features
- **In-Memory Cache**: It doesn't require third-party dependencies like redis or memcached, unleashes the full speed of local memory accessing.
- **LFU Eviction**: The eviction mechanism implements time-decayed access frequency counting using [exponential moving average](https://en.wikipedia.org/wiki/Exponential_smoothing) to ensure recent hot pages stay in cache, and a botnet hitting random URLs can't have much effect.
- **Hot Reload**: It responds to the standard systemd reload signal `SIGHUP`, and is much safer than nginx etc., if new config contains error it simply logs a warning and doesn't update anything.
- **Multi-Host Routing**: You can configure it to cache multiple websites at once using a map of public URLs to internal URLs, see `rules.targets` option in [config.yaml](./config.yaml).
- **Prometheus Telemetry**: Supports standard go runtime / process metrics, and several custom metrics for monitoring cache pool status and upstream health.
- **Cloudflare Turnstile Integration**: [Turnstile challenges](https://developers.cloudflare.com/turnstile/) are displayed only if the visited page is not in cache, reduce the impact on SEO and UX. This is particularly useful against random scans from bots and blocks some injection tools as well, since these tools usually test injection using invalid URL queries.

DeDDoS is designed specificly for the type of DDoS that targets CPU and database bottlenecks, it works well as an emergent solution. If your website doesn't update so often, you can even deploy dddos permanently as a page cache. **Adaptive rate limiting** is also a planned feature, currently I implemented a modified version of Uber's cinnamon load shedder architecture in private branch, but haven't tested it yet.

## Usage
Installation (Go 1.26+, no windows support planned):
```sh
go install github.com/klinoklaz/dddos@latest
```

Run against a single upstream target:
```sh
dddos -t http://localhost:8080
```

Use a config file:
```sh
# This comes with detailed descriptions for every option,
# but may also get you some unusable options because they're under developing
wget https://github.com/klinoklaz/dddos/blob/main/config.yaml
# Or generate a default one (outputs only valid options in your version):
# dddos -g yaml -t http://localhost:8080 > config.yaml
vim config.yaml
dddos -f config.yaml
```

To keep it running after logging out from ssh:
```sh
# If you don't want to bother with systemd:
# nohup dddos -f config.yaml &
# Else:
wget https://github.com/klinoklaz/dddos/blob/main/dddos.service
vim dddos.service
sudo mv dddos.service /usr/lib/systemd/system/
sudo systemctl enable --now dddos.service
```

Reload configuration (if you didn't use systemd):
```sh
kill -HUP $(pgrep dddos)
```

## Example With Nginx
A standalone cache proxy setup has some limitations:

- Your contents may be updated at any time, but the cache won't change automatically.
- The proxy can't distinguish between pseudo-static contents (usually html, js, css) and static assets (jpg, zip), and caching static assets brings little performance boost while consuming large amounts of memory.

So you may prefer to use it alongside other reverse proxy services to enable you to switch between cached and realtime content, or route some requests to filesystem. Below is an example setup with nginx:

```nginx
# Your real backend (some PHP CMS)
server {
    # Set rules.target to http://127.0.0.1:2323 in config.yaml
    listen 127.0.0.1:2323;
    root /var/www/html;
    location / {
        index index.php;
        try_files $uri $uri/ /index.php$is_args$args;
    }
    location ~ \.php {
        include fastcgi_params;
        fastcgi_pass unix:/var/run/php/php8.5-fpm.sock;
        fastcgi_index index.php;
        fastcgi_param SCRIPT_FILENAME $document_root/$fastcgi_script_name;
    }
}
# Cache proxy
server {
    listen 80;
    root /var/www/html;
    location / {
        index index.php;
        # Serve static assets from filesystem
        try_files $uri $uri/ /index.php$is_args$args;
    }
    location ~ \.php$ {
        # Set server.real_ip_header to X-Real-IP in config.yaml
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header Host $host;
        proxy_request_buffering off;
        proxy_redirect off;
        # You can also make dddos listen on a unix socket for performance
        proxy_pass http://127.0.0.1:3456$request_uri;
    }
}
```