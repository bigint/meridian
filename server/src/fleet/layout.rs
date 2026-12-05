//! How a loaded board is shown: the view, the state filter, the attention
//! list, rows and pages, and groups by a label. All in memory, from the
//! cells `Board::load` read.

use std::collections::{BTreeMap, HashMap, HashSet};
use uuid::Uuid;

use super::board::{Board, Cell, LABELS};
use super::state::State;

/// Rows on one page of the grid.
pub const PER_PAGE: usize = 25;
/// Past this many servers the grid groups by region on its own.
pub const AUTO_GROUP_ABOVE: usize = 30;
/// Past this many quiet servers, the attention list names them as one item.
const QUIET_ITEMS: usize = 3;

/// What the grid's rows are.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum View {
    /// A row per app, a column per server.
    Apps,
    /// A row per server, a column per app.
    Servers,
}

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

/// The page of rows asked for, kept within range.
#[derive(Clone, Debug)]
pub struct Page {
    /// How many rows every page holds together.
    pub rows: usize,
    /// How many pages, at least one.
    pub count: usize,
    /// This page, from 1.
    pub number: usize,
    /// The row ids on this page: app ids in the apps view, server ids in the
    /// servers view.
    pub ids: Vec<Uuid>,
}

/// One block of the grid: the cells whose server has one value of the label
/// the board groups by (or all of them, ungrouped).
#[derive(Clone, Debug)]
pub struct Group<'a> {
    pub name: String,
    /// Row ids on the page with a cell here, in page order.
    pub rows: Vec<Uuid>,
    /// Column ids, by name.
    pub columns: Vec<Uuid>,
    pub cells: Vec<&'a Cell>,
}

impl Board {
    pub fn view(&self) -> View {
        if self.filters.view == "servers" {
            View::Servers
        } else {
            View::Apps
        }
    }

    /// The state filter, when it names a state.
    pub fn state_filter(&self) -> Option<State> {
        State::parse(&self.filters.state)
    }

    /// Every cell, whatever the state filter.
    pub fn all_cells(&self) -> &[Cell] {
        &self.all
    }

    /// The cells after the state filter.
    pub fn cells(&self) -> impl Iterator<Item = &Cell> {
        let state = self.state_filter();
        self.all
            .iter()
            .filter(move |c| state.is_none_or(|s| c.state == s))
    }

    /// How many cells are in each state, every state present, whatever the
    /// state filter.
    pub fn summary(&self) -> BTreeMap<State, usize> {
        let mut out: BTreeMap<State, usize> = State::ALL.into_iter().map(|s| (s, 0)).collect();
        for cell in &self.all {
            *out.entry(cell.state).or_default() += 1;
        }
        out
    }

    /// The label the grid is grouped by: the one asked for, none when asked
    /// for "none", else region once the fleet is large or spans regions.
    pub fn group_by(&self) -> Option<&'static str> {
        if self.filters.group == "none" {
            return None;
        }
        if let Some(label) = LABELS.iter().find(|l| **l == self.filters.group) {
            return Some(label);
        }
        let regions: HashSet<&str> = self
            .servers
            .values()
            .map(|s| s.label("region"))
            .filter(|r| !r.is_empty())
            .collect();
        (self.servers.len() > AUTO_GROUP_ABOVE || regions.len() > 1).then_some("region")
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
                State::Missing | State::Drifted | State::Stray => items.push(AttentionItem {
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

    /// The grid's rows after the state filter: apps by name, or servers by
    /// group then name.
    pub fn rows(&self) -> Vec<Uuid> {
        let mut seen = HashSet::new();
        let mut rows: Vec<Uuid> = self
            .cells()
            .map(|c| self.row_of(c))
            .filter(|id| seen.insert(*id))
            .collect();
        match self.view() {
            View::Apps => rows.sort_by_cached_key(|id| self.app_name(*id)),
            View::Servers => {
                let group = self.group_by();
                rows.sort_by_cached_key(|id| {
                    let host = &self.servers[id];
                    (group.map_or("", |g| host.label(g)), host.name())
                });
            }
        }
        rows
    }

    /// The page the filters ask for.
    pub fn page(&self) -> Page {
        let rows = self.rows();
        let count = rows.len().div_ceil(PER_PAGE).max(1);
        let asked = usize::try_from(self.filters.page).unwrap_or(0);
        let number = asked.clamp(1, count);
        let start = (number - 1) * PER_PAGE;
        let ids = rows
            .get(start..rows.len().min(start + PER_PAGE))
            .unwrap_or_default()
            .to_vec();
        Page {
            rows: rows.len(),
            count,
            number,
            ids,
        }
    }

    /// The page's cells, grouped by the board's label, by group name.
    pub fn groups(&self, page: &Page) -> Vec<Group<'_>> {
        let visible: HashSet<Uuid> = page.ids.iter().copied().collect();
        let group = self.group_by();
        let mut by_name: BTreeMap<&str, Vec<&Cell>> = BTreeMap::new();
        for cell in self.cells() {
            if !visible.contains(&self.row_of(cell)) {
                continue;
            }
            let name = group.map_or("", |g| self.servers[&cell.server_id].label(g));
            by_name.entry(name).or_default().push(cell);
        }
        by_name
            .into_iter()
            .map(|(name, cells)| {
                let rows_here: HashSet<Uuid> = cells.iter().map(|c| self.row_of(c)).collect();
                let mut seen = HashSet::new();
                let mut columns: Vec<Uuid> = cells
                    .iter()
                    .map(|c| self.column_of(c))
                    .filter(|id| seen.insert(*id))
                    .collect();
                columns.sort_by_cached_key(|id| self.column_name(*id));
                Group {
                    name: name.to_owned(),
                    rows: page
                        .ids
                        .iter()
                        .copied()
                        .filter(|id| rows_here.contains(id))
                        .collect(),
                    columns,
                    cells,
                }
            })
            .collect()
    }

    /// How many stray cells each server has, after the state filter.
    pub fn stray_counts(&self) -> HashMap<Uuid, usize> {
        let mut out = HashMap::new();
        for cell in self.cells().filter(|c| c.state == State::Stray) {
            *out.entry(cell.server_id).or_default() += 1;
        }
        out
    }

    fn row_of(&self, cell: &Cell) -> Uuid {
        match self.view() {
            View::Apps => cell.app_id,
            View::Servers => cell.server_id,
        }
    }

    fn column_of(&self, cell: &Cell) -> Uuid {
        match self.view() {
            View::Apps => cell.server_id,
            View::Servers => cell.app_id,
        }
    }

    fn column_name(&self, id: Uuid) -> &str {
        match self.view() {
            View::Apps => self.servers[&id].name(),
            View::Servers => self.app_name(id),
        }
    }

    fn app_name(&self, id: Uuid) -> &str {
        &self.apps[&id].service
    }
}
