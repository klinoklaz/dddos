# DeDDoS
A lightweight cache proxy designed to withstand DDoS. Useful for blogs, wikis, small news sites and other low budget content websites.

## What's It For
DeDDoS (`dddos` hereafter) is designed specificly for the type of DDoS that targets CPU or database bottlenecks, and works best as an emergent solution, you can permanently deploy it as well if your site doesn't need frequent updating. It also defends against mass scraping from annoying AI training bots, however this tool doesn't focus on identifying and filtering unwanted traffic.

Websites who prioritize usability over fighting bots, or just don't mind being scraped (e.g. you're hosting political propaganda) will benefit most from using `dddos`, it improves the biggest limitation of proof-of-work challenges that you have to either sacrifice UX/SEO or dig into complex filter tuning, by combining PoW challenge with caching. The tradeoff is keeping the cache constantly up-to-date will need an API.

## What It Does
`dddos` caches your webpages in memory for a specified period of time and only displays PoW challenges when the visited page is not in cache, drastically reduce user friction. It doesn't come with a PoW component bundled in though, the challenge generation currently relies on Cloudflare. If you don't provide Cloudflare keys then it's just an LFU cache.

The caching layer implements time-decayed LFU eviction using [exponential moving average](https://en.wikipedia.org/wiki/Exponential_smoothing) to ensure recent hot pages stay in cache, and a botnet hitting random URLs can't have much effect. There's also an adaptive rate limiting feature under developing, the goal is to trigger challenges only on overload & cache miss, making the defense system mostly invisible to visitors.

A list of features & planned features:
- [x] in-memory cache, no third-party dependency
- [x] LFU eviction and optional expiry setting
- [x] deduplicate cache entry when different webpages have exactly same content
- [x] hot reload, much safer than nginx etc. because it doesn't crash if new configuration contains error
- [x] cache multiple websites at once, see `rules.targets` option in [`config.yaml`](./config.yaml)
- [x] [cloudflare turnstile](https://developers.cloudflare.com/turnstile/) integration
- [x] prometheus telemetry
- [x] supports distributed deployment, see the `secret` field in `config.yaml`
- [ ] adaptive rate limiting, currently I'm experimenting with a modified version of [Uber's cinnamon load shedder](https://www.uber.com/us/en/blog/cinnamon-using-century-old-tech-to-build-a-mean-load-shedder/) architecture in private branch, this feature probably won't be released on github
- [ ] compatibility with self-hosted PoW challenges (e.g. [Anubis](https://github.com/techaroHQ/anubis))
- [ ] APIs to customize cache-bypass routing rules
- [ ] APIs to inspect and manipulate cache entries directly
- [ ] (undecided) passing challenge tokens using `Proxy-Authorization` header or url query since many people dislike cookies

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

- Your contents may be updated at any time, but the cache may not reflect your changes right away.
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

## Go Code Style
* Max line length is 80 characters. Example formatter command: `golines -w --max-len=80 --shorten-comments <file>`
* Keep identifier names within 1~4 words, prefer descriptive comments over verbose identifiers
* Reduce deep nesting and be aware of the balance of code blocks
* Expand complex expressions, don't cram large expressions in one line; don't put long assignments after `if`/`for`