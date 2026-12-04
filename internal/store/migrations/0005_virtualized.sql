-- Whether a result ran in a VM, on bare metal or in a container is a
-- headline fact on the list. virtualized holds what the client's
-- systemd-detect-virt said ("kvm", "none", "docker", …), lowercased;
-- NULL when the client didn't report it. Existing rows take it from their
-- stored document.
ALTER TABLE submissions ADD COLUMN virtualized text;
UPDATE submissions SET virtualized = nullif(lower(btrim(payload #>> '{environment,virtualized}')), '');
