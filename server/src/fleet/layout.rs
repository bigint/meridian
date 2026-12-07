use std::collections::HashMap;
use uuid::Uuid;

use super::board::{Board, Cell};
use super::state::State;

const QUIET_ITEMS: usize = 3;

#[derive(Clone, Debug)]
pub struct AttentionItem {
    pub state: State,
    pub app_id: Option<Uuid>,
    pub server_id: Option<Uuid>,
    pub count: usize,
}

impl Board {
    pub fn all_cells(&self) -> &[Cell] {
        &self.all
    }

    pub fn attention(&self) -> Vec<AttentionItem> {
        let mut items = Vec::new();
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

    pub fn stray_counts(&self) -> HashMap<Uuid, usize> {
        let mut out = HashMap::new();
        for cell in self.all.iter().filter(|c| c.state == State::Stray) {
            *out.entry(cell.server_id).or_default() += 1;
        }
        out
    }
}
