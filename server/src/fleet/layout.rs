//! What needs attention on a loaded board, and stray counts per server.

use std::collections::HashMap;
use uuid::Uuid;

use super::board::{Board, Cell};
use super::state::State;

/// Past this many quiet servers, the attention list names them as one item.
const QUIET_ITEMS: usize = 3;

/// Something a person should look at. A quiet server is one item for all
/// its cells, without an app; more than three are one item for all of them,
/// without either.
#[derive(Clone, Debug)]
pub struct AttentionItem {
    pub state: State,
    pub app_id: Option<Uuid>,
    pub server_id: Option<Uuid>,
    pub count: usize,
}

impl Board {
    /// Every cell, by service name then server name.
    pub fn all_cells(&self) -> &[Cell] {
        &self.all
    }

    /// What needs a person, in the order they should look at it: by state,
    /// then app, then server.
    pub fn attention(&self) -> Vec<AttentionItem> {
        let mut items = Vec::new();
        // Quiet servers in the order their first cell comes, with how many
        // cells each has.
        let mut quiet: Vec<(Uuid, usize)> = Vec::new();
        for cell in &self.all {
            match cell.state {
                State::Missing | State::Stray => items.push(AttentionItem {
                    state: cell.state,
                    app_id: Some(cell.app_id),
                    server_id: Some(cell.server_id),
                    count: 1,
                }),
                State::Stale => match quiet.iter_mut().find(|(id, _)| *id == cell.server_id) {
                    Some((_, count)) => *count += 1,
                    None => quiet.push((cell.server_id, 1)),
                },
                State::InSync | State::Unknown => {}
            }
        }
        if quiet.len() > QUIET_ITEMS {
            items.push(AttentionItem {
                state: State::Stale,
                app_id: None,
                server_id: None,
                count: quiet.len(),
            });
        } else {
            items.extend(quiet.into_iter().map(|(id, count)| AttentionItem {
                state: State::Stale,
                app_id: None,
                server_id: Some(id),
                count,
            }));
        }
        items.sort_by_cached_key(|item| {
            let app = item
                .app_id
                .and_then(|id| self.apps.get(&id))
                .map_or("", |a| a.service.as_str());
            let server = item
                .server_id
                .and_then(|id| self.servers.get(&id))
                .map_or("", |s| s.name());
            (item.state.attention_rank(), app, server)
        });
        items
    }

    /// How many stray cells each server has.
    pub fn stray_counts(&self) -> HashMap<Uuid, usize> {
        let mut out = HashMap::new();
        for cell in self.all.iter().filter(|c| c.state == State::Stray) {
            *out.entry(cell.server_id).or_default() += 1;
        }
        out
    }
}
