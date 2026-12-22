-- The message payload in public.messages, appended as the view's last column so existing
-- readers are unchanged. With the indexed fields and the deployment's domains it rebuilds
-- the whole message, which a visitor needs to execute a transfer from their own wallet.
-- Grants on the view carry over; public.account_transfers returns the new column too.

create or replace view public.messages with (security_invoker = true) as
select '0x' || encode(m.id, 'hex')                as id,
       m.src_chain::text                          as src_chain,
       m.dst_chain::text                          as dst_chain,
       '0x' || encode(m.src_app, 'hex')           as src_app,
       '0x' || encode(m.dst_app, 'hex')           as dst_app,
       m.nonce::text                              as nonce,
       '0x' || encode(m.sender, 'hex')            as sender,
       '0x' || encode(m.recipient, 'hex')         as recipient,
       m.amount::text                             as amount,
       m.fee::text                                as fee,
       '0x' || encode(m.sent_tx, 'hex')           as sent_tx,
       m.sent_block::bigint                       as sent_block,
       m.sent_block_time,
       '0x' || encode(e.tx, 'hex')                as executed_tx,
       e.block::bigint                            as executed_block,
       e.block_time                               as executed_block_time,
       '0x' || encode(e.executor, 'hex')          as executor,
       -- SPEC §6.7: a Neutron message at height H is proven against the app hash in header H+1.
       -- SPEC §7.2: a Sepolia message in block B is proven against the state root of any block >= B.
       case
         when e.id is not null then 'executed'
         when m.src_chain = 'neutron' and exists (
           select 1 from tessera.tm_headers h where h.status = 'finalized' and h.height > m.sent_block) then 'provable'
         when m.src_chain = 'sepolia' and exists (
           select 1 from tessera.eth_execution_headers x where x.block_number >= m.sent_block) then 'provable'
         else 'sent'
       end                                        as stage,
       extract(epoch from (e.block_time - m.sent_block_time)) as latency_seconds,
       '0x' || encode(m.payload, 'hex')           as payload
  from tessera.messages m
  left join tessera.message_executions e on e.id = m.id;
