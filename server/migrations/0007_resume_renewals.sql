-- A renewal is no longer given up while the certificate it replaces is still
-- good: those given up before are tried again.
UPDATE certificates SET state = 'issued', next_try_at = now(), updated_at = now()
WHERE state = 'failed' AND chain_pem IS NOT NULL AND not_after > now();
