//! `delos-ps-pc --test …`: the app without its window, for tests/pc.py.
use crate::core::{api::{self, Api}, conf::Mode, queue::{Core, State}};
use std::time::Duration;

pub fn run(args: Vec<String>) -> anyhow::Result<()> {
    tokio::runtime::Runtime::new()?.block_on(async move {
        let core = Core::new();
        let a: Vec<&str> = args.iter().map(String::as_str).collect();
        match a[..] {
            ["pair", server] => {
                let server = api::clean_address(server)?;
                core.set_conf(|c| c.server = server)?;
                let mut c = core.conf.lock().unwrap().clone();
                c.key.clear();
                let mut api = Api::new(&c)?;
                let (secret, code) = match api.pair_start("Test PC").await {
                    Err(e) if e.is::<api::UnknownCert>() => {
                        let pin = e.downcast::<api::UnknownCert>()?.0;
                        println!("pin {pin}");
                        c.pin = pin.clone();
                        core.set_conf(|c| c.pin = pin)?;
                        api = Api::new(&c)?;
                        api.pair_start("Test PC").await?
                    }
                    r => r?,
                };
                println!("code {code}");
                loop {
                    if let Some(key) = api.pair_poll(&secret).await? {
                        core.set_conf(|c| c.key = key)?;
                        println!("paired {}", core.api()?.me().await?);
                        return Ok(());
                    }
                    tokio::time::sleep(Duration::from_millis(300)).await;
                }
            }
            // add live|first <title id> [console]: adds everything of a title; then runs until nothing is left to do
            ["add", mode, title, ref rest @ ..] => {
                core.start();
                let items: Vec<_> = core.api()?.library().await?.0.into_iter().filter(|i| i.title_id == title && i.warning.is_empty()).collect();
                let consoles = core.api()?.consoles().await?;
                let c = rest.first().map(|_| consoles.first().expect("a console"));
                println!("added {}", core.add(items, if mode == "live" { Mode::Live } else { Mode::First }, c)?);
                follow(&core).await;
                Ok(())
            }
            ["go"] => { core.start(); follow(&core).await; Ok(()) }
            ["resend"] => {
                core.start();
                let consoles = core.api()?.consoles().await?;
                for j in core.view().jobs { core.send(&j.id, &consoles[0]); }
                follow(&core).await;
                Ok(())
            }
            ["clear"] => { for j in core.view().jobs { core.remove(&j.id, true); } tokio::time::sleep(Duration::from_secs(1)).await; Ok(()) }
            _ => anyhow::bail!("unknown test command"),
        }
    })
}

async fn follow(core: &Core) {
    let mut said = String::new();
    loop {
        tokio::time::sleep(Duration::from_millis(200)).await;
        let v = core.view();
        let now: Vec<String> = v.jobs.iter().map(|j| format!("{}:{:?}:{}", j.item.kind, j.state, j.note)).collect();
        let now = now.join(" | ");
        if now != said { println!("{now}"); said = now; }
        if v.jobs.iter().all(|j| matches!(j.state, State::Done | State::Failed | State::Paused) || j.state == State::Here && j.console.is_empty()) { return; }
    }
}
