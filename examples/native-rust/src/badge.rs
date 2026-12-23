//! A route that Rust answers by itself, with no PHP: `/badge/{up}/{total}`
//! is a small SVG of the uptime, for a README or a dashboard to embed.
//! server.php names it with `new RustRoute('monitor.badge')`.

use cairo::http::{header, StatusCode};

/// The badge of `up` checks that passed among `total`. Its numbers come
/// from the path, so they are checked here: nothing of the app's PHP runs
/// before this function.
pub fn badge(_ctx: &cairo::Context, req: cairo::Request) -> cairo::Response {
    let number = |name| cairo::param(&req, name).and_then(|v| v.parse::<i64>().ok());
    let (Some(up), Some(total)) = (number("up"), number("total")) else {
        return answer(StatusCode::NOT_FOUND, "text/plain", "not found\n".into());
    };
    let percent = match crate::monitor::uptime_of(up, total) {
        Ok(percent) => percent,
        Err(_) => {
            return answer(
                StatusCode::UNPROCESSABLE_ENTITY,
                "text/plain",
                "invalid counts\n".into(),
            )
        }
    };
    let color = if percent >= 99.0 {
        "#2e7d32"
    } else if percent >= 95.0 {
        "#f9a825"
    } else {
        "#c62828"
    };
    let svg = format!(
        r##"<svg xmlns="http://www.w3.org/2000/svg" width="110" height="20" role="img" aria-label="uptime {percent:.1}%"><rect width="60" height="20" fill="#555"/><rect x="60" width="50" height="20" fill="{color}"/><g fill="#fff" font-family="sans-serif" font-size="11"><text x="6" y="14">uptime</text><text x="65" y="14">{percent:.1}%</text></g></svg>"##
    );
    answer(StatusCode::OK, "image/svg+xml", svg)
}

fn answer(status: StatusCode, kind: &'static str, body: String) -> cairo::Response {
    let mut res = cairo::Response::new(body.into_bytes());
    *res.status_mut() = status;
    res.headers_mut()
        .insert(header::CONTENT_TYPE, header::HeaderValue::from_static(kind));
    res.headers_mut().insert(
        header::CACHE_CONTROL,
        header::HeaderValue::from_static("max-age=60"),
    );
    res
}
