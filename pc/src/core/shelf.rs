//! The library by title: a game with its updates and add-ons.
use super::{api::Item, newer};
use std::collections::{BTreeMap, HashMap};

#[derive(Clone, Debug, PartialEq)]
pub struct Title { pub id: String, pub name: String, pub platform: String, pub icon: Option<String>, pub items: Vec<Item> }

pub fn titles(items: &[Item]) -> Vec<Title> {
    let mut m: BTreeMap<String, Vec<Item>> = BTreeMap::new();
    for i in items {
        let key = if i.title_id.is_empty() { i.id.clone() } else { i.title_id.clone() };
        m.entry(key).or_default().push(i.clone());
    }
    let mut out: Vec<Title> = m.into_iter().map(|(id, mut v)| {
        v.sort_by(|a, b| a.rank().cmp(&b.rank()).then_with(|| if newer(&a.version, &b.version) { std::cmp::Ordering::Less } else { std::cmp::Ordering::Greater }));
        let head = &v[0];
        Title { id, name: if head.title.is_empty() { head.file.clone() } else { head.title.clone() }, platform: head.platform.clone(), icon: v.iter().find(|i| i.has_icon).map(|i| i.id.clone()), items: v }
    }).collect();
    out.sort_by_key(|t| t.name.to_lowercase());
    out
}

impl Title {
    pub fn good(&self) -> Vec<Item> { self.items.iter().filter(|i| i.warning.is_empty()).cloned().collect() }

    /// The game once, its newest update, every add-on; without what the console has already.
    pub fn wanted(&self, have: Option<&HashMap<String, String>>) -> Vec<Item> {
        let on = have.and_then(|h| h.get(&self.id));
        let good = self.good();
        let first = |kind: &str| good.iter().find(|i| i.kind == kind).cloned();
        let mut out: Vec<Item> = first("game").into_iter().filter(|_| on.is_none()).collect();
        out.extend(first("patch").filter(|p| on.is_none_or(|v| newer(&p.version, v))));
        out.extend(good.iter().filter(|i| i.rank() > 1).cloned());
        out
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    fn item(id: &str, kind: &str, v: &str, warning: &str) -> Item {
        Item { id: id.into(), kind: kind.into(), version: v.into(), title_id: "CUSA1".into(), title: "T".into(), warning: warning.into(), ..Default::default() }
    }
    #[test]
    fn what_is_wanted() {
        let t = titles(&[item("d", "dlc", "", ""), item("p1", "patch", "01.09", ""), item("g", "game", "01.00", ""), item("p2", "patch", "01.10", ""), item("p3", "patch", "01.11", "incomplete")]);
        assert_eq!(t.len(), 1);
        let ids = |v: Vec<Item>| v.iter().map(|i| i.id.clone()).collect::<Vec<_>>().join(" ");
        let have = |v: &str| HashMap::from([("CUSA1".to_string(), v.to_string())]);
        assert_eq!(ids(t[0].wanted(None)), "g p2 d");
        assert_eq!(ids(t[0].wanted(Some(&have("01.09")))), "p2 d");
        assert_eq!(ids(t[0].wanted(Some(&have("01.10")))), "d");
    }
}
