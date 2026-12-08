use base64::Engine as _;
use base64::engine::general_purpose::STANDARD;
use meridian_proto::runtime::report;

use super::Pass;
use crate::cloudflare::client::Tunnel;
use crate::cloudflare::rows::{self, TunnelRow};
use crate::cloudflare::{CloudflareError, ORIGIN};
use crate::store;
use crate::vault::Binding;

impl Pass<'_> {
    /// Old connectors keep their connections, and meridian-node stops the old one only once the new one connects, so no gap.
    pub(super) async fn rotate(
        &self,
        region: &str,
        tunnel_id: &str,
    ) -> Result<(), CloudflareError> {
        let account = &self.settings.account_id;
        let mut secret = [0u8; 32];
        rand::fill(&mut secret);
        self.client
            .set_tunnel_secret(account, tunnel_id, &STANDARD.encode(secret))
            .await?;
        let token = self.client.tunnel_token(account, tunnel_id).await?;
        let sealed = self.vault.seal_str(Binding::TunnelToken, &token)?;
        let mut tx = self.store.write().await?;
        rows::set_tunnel_made(
            &mut *tx,
            region,
            Some(tunnel_id),
            Some(&sealed),
            store::now(),
        )
        .await?;
        tx.commit().await?;
        tracing::info!(
            region,
            "cloudflare: the tunnel's token changed after a node lost its access"
        );
        Ok(())
    }

    /// Named before Cloudflare makes it, so a pass that crashes after finds it by name.
    pub(super) async fn new_row(&self, region: &str) -> Result<TunnelRow, CloudflareError> {
        let mut suffix = [0u8; 3];
        rand::fill(&mut suffix);
        let name = format!("meridian-{}", hex::encode(suffix));
        let mut tx = self.store.write().await?;
        let row = rows::create_tunnel(
            &mut *tx,
            region,
            &self.settings.account_id,
            &name,
            store::now(),
        )
        .await?;
        tx.commit().await?;
        Ok(row)
    }

    pub(super) async fn make(&self, row: &TunnelRow) -> Result<String, CloudflareError> {
        let account = &self.settings.account_id;
        let tunnel = match self.client.find_tunnel(account, &row.name).await? {
            Some(tunnel) => tunnel,
            None => self.client.create_tunnel(account, &row.name).await?,
        };
        self.client
            .configure_tunnel(account, &tunnel.id, ORIGIN)
            .await?;
        let token = self.client.tunnel_token(account, &tunnel.id).await?;
        let sealed = self.vault.seal_str(Binding::TunnelToken, &token)?;
        let mut tx = self.store.write().await?;
        rows::set_tunnel_made(
            &mut *tx,
            &row.region,
            Some(&tunnel.id),
            Some(&sealed),
            store::now(),
        )
        .await?;
        tx.commit().await?;
        Ok(tunnel.id)
    }

    /// A tunnel Cloudflare says is gone is looked for by name first: a new tunnel means a new token on every node.
    pub(super) async fn check(
        &mut self,
        row: &TunnelRow,
        tunnel_id: &str,
    ) -> Result<Option<Tunnel>, CloudflareError> {
        let account = &self.settings.account_id;
        let found = self.client.get_tunnel(account, tunnel_id).await;
        let gone = match &found {
            Ok(tunnel) => tunnel.deleted(),
            Err(err) if err.is_not_found() => self
                .client
                .find_tunnel(account, &row.name)
                .await
                .is_ok_and(|named| named.is_none_or(|t| t.id != tunnel_id)),
            Err(_) => false,
        };
        if gone {
            self.moved = true;
            let mut tx = self.store.write().await?;
            rows::set_tunnel_made(&mut *tx, &row.region, None, None, store::now()).await?;
            tx.commit().await?;
            return Ok(None);
        }
        let tunnel = match found {
            Ok(tunnel) => tunnel,
            Err(err) => {
                self.note(row, &err).await;
                return Err(err);
            }
        };
        let status = Some(tunnel.status.as_str()).filter(|s| !s.is_empty());
        let connections = i64::try_from(tunnel.connections()).unwrap_or(i64::MAX);
        if status != row.status.as_deref() || connections != row.connections {
            self.moved = true;
        }
        let mut tx = self.store.write().await?;
        rows::set_tunnel_status(
            &mut *tx,
            &row.region,
            status,
            connections,
            None,
            store::now(),
        )
        .await?;
        tx.commit().await?;
        Ok(Some(tunnel))
    }

    pub(super) async fn note(&self, row: &TunnelRow, err: &CloudflareError) {
        let message = report(err);
        let noted = async {
            let mut tx = self.store.write().await?;
            rows::set_tunnel_status(
                &mut *tx,
                &row.region,
                row.status.as_deref(),
                row.connections,
                Some(&message),
                store::now(),
            )
            .await?;
            tx.commit().await
        };
        if let Err(err) = noted.await {
            tracing::warn!(error = %report(&err), "cloudflare: note the tunnel's error");
        }
    }

    pub(super) async fn drop_tunnel(&mut self, row: &TunnelRow) -> Result<(), CloudflareError> {
        if let Some(id) = &row.tunnel_id {
            self.client.delete_tunnel(&row.account_id, id).await?;
        }
        self.moved = true;
        let mut tx = self.store.write().await?;
        rows::delete_tunnel(&mut *tx, &row.region).await?;
        tx.commit().await?;
        Ok(())
    }
}
