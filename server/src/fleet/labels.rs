//! Where the map's names go. Only the hub and the sites that need attention
//! or are being deployed to are named, each where it overlaps no other name
//! and no dot.

use std::collections::HashMap;

use super::geometry::{Rect, round1};
use super::worldmap::WorldMap;

/// The hub's dot radius.
pub const HUB_RADIUS: f64 = 6.0;
/// A character's width and a line's height in map units, at the label size.
const CHAR_WIDTH: f64 = 6.2;
const LABEL_HEIGHT: f64 = 11.0;
/// The gap between a dot and a name beside it.
const GAP: f64 = 3.0;
/// How far out a name moved off its dot may go, nearer first.
const DISTANCES: [f64; 2] = [18.0, 30.0];
/// The directions a moved name may go: up, down, right, left, then the
/// diagonals.
const DIRECTIONS: [(f64, f64); 8] = [
    (0.0, -1.0),
    (0.0, 1.0),
    (1.0, 0.0),
    (-1.0, 0.0),
    (1.0, -1.0),
    (-1.0, -1.0),
    (1.0, 1.0),
    (-1.0, 1.0),
];

/// Where a name goes, and the leader line back to its dot when it moved off
/// it.
#[derive(Clone, Debug)]
pub struct MapLabel {
    pub text: String,
    pub x: f64,
    pub y: f64,
    /// SVG's text-anchor: start, middle or end.
    pub anchor: &'static str,
    /// The leader's end at the dot, `[x, y]`; `None` beside the dot.
    pub leader: Option<[f64; 2]>,
    area: Rect,
}

/// The hub's place and name, when Meridian knows where it is.
#[derive(Clone, Debug)]
pub struct Hub<'a> {
    pub x: f64,
    pub y: f64,
    pub name: &'a str,
}

/// Something to name: a site (by key) or the hub.
struct Item {
    key: Option<i64>,
    x: f64,
    y: f64,
    r: f64,
    text: String,
    size: usize,
}

impl WorldMap<'_> {
    /// Places the names: the hub's first, then bigger sites before smaller
    /// ones. Each tries beside its dot, then further out with a leader line,
    /// and keeps its first spot if nothing is free. Returns the sites' by
    /// key, and the hub's.
    pub fn labels(&self, hub: Option<&Hub>) -> (HashMap<i64, MapLabel>, Option<MapLabel>) {
        let mut dots: Vec<Rect> = self
            .sites
            .iter()
            .map(|s| Rect::around(s.x, s.y, s.radius()))
            .collect();
        if let Some(hub) = hub {
            dots.push(Rect::around(hub.x, hub.y, HUB_RADIUS));
        }

        let mut items: Vec<Item> = self
            .sites
            .iter()
            .filter(|s| s.state().needs_attention() || s.deploying)
            .map(|s| Item {
                key: Some(s.key),
                x: s.x,
                y: s.y,
                r: s.radius(),
                text: s.name().to_owned(),
                size: s.servers.len(),
            })
            .collect();
        items.sort_by(|a, b| b.size.cmp(&a.size).then(a.key.cmp(&b.key)));
        if let Some(hub) = hub {
            items.insert(
                0,
                Item {
                    key: None,
                    x: hub.x,
                    y: hub.y,
                    r: HUB_RADIUS,
                    text: hub.name.to_owned(),
                    size: 0,
                },
            );
        }

        let mut taken: Vec<Rect> = Vec::new();
        let mut placed = HashMap::new();
        let mut hub_label = None;
        for item in items {
            let own = Rect::around(item.x, item.y, item.r);
            let mut candidates = positions(&item.text, item.x, item.y, item.r);
            let free = candidates.iter().position(|c| {
                !taken.iter().any(|t| c.area.overlaps(t))
                    && !dots.iter().any(|d| *d != own && c.area.overlaps(d))
            });
            let choice = candidates.swap_remove(free.unwrap_or(0));
            taken.push(choice.area);
            match item.key {
                Some(key) => {
                    placed.insert(key, choice);
                }
                None => hub_label = Some(choice),
            }
        }
        (placed, hub_label)
    }
}

/// Every spot a name may go, in order of preference: above, below, right
/// and left of its dot, then out in each direction with a leader line.
fn positions(text: &str, x: f64, y: f64, r: f64) -> Vec<MapLabel> {
    // Precision: a name is never near 2^52 characters.
    #[allow(clippy::cast_precision_loss)]
    let width = text.chars().count() as f64 * CHAR_WIDTH;
    let label = |cx: f64, cy: f64, anchor: &'static str, leader: Option<[f64; 2]>| {
        let left = match anchor {
            "start" => cx,
            "end" => cx - width,
            _ => cx - width / 2.0,
        };
        MapLabel {
            text: text.to_owned(),
            x: round1(cx),
            y: round1(cy),
            anchor,
            leader,
            area: Rect {
                left,
                top: cy - LABEL_HEIGHT / 2.0,
                right: left + width,
                bottom: cy + LABEL_HEIGHT / 2.0,
            },
        }
    };
    let mut out = vec![
        label(x, y - r - GAP - LABEL_HEIGHT / 2.0, "middle", None),
        label(x, y + r + GAP + LABEL_HEIGHT / 2.0, "middle", None),
        label(x + r + GAP, y, "start", None),
        label(x - r - GAP, y, "end", None),
    ];
    for (dx, dy) in DIRECTIONS {
        for distance in DISTANCES {
            let anchor = if dx > 0.0 {
                "start"
            } else if dx < 0.0 {
                "end"
            } else {
                "middle"
            };
            let leader = [round1(x + dx * r * 0.7), round1(y + dy * r * 0.7)];
            out.push(label(
                x + dx * (r + distance),
                y + dy * (r + distance * 0.6),
                anchor,
                Some(leader),
            ));
        }
    }
    out
}
