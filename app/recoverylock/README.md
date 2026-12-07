# Columbus-5 recovery lock

A listed account may sign a bank send to its configured recovery address, undelegate, withdraw rewards or commission, set its withdraw address, or execute a permitted contract exit. A configured fee payer must co-sign and pay a nonzero fee directly, without a fee granter. A listed account may revoke its own authz grant with a direct, top-level `MsgRevoke` under the same fee rules. Set the withdraw address to the listed account or its recovery address in a separate transaction before undelegating or withdrawing.

The bank restriction admits the exact reverse-charge debit for a recovery send when Terra charges tax from the principal. If the fee covers the tax, the fee payer pays it. The lock applies from the activation height through the block before expiry, as determined by consensus block time.

Contract exits require the running code checksum in the manifest and are checked again at execution. The recovery lock also checks CW20 allowance spends and CW721 owner approvals on routed calls and ICS-20 wasm hooks.

The columbus-5 app requires a complete production manifest. The chain team sets the activation height, expiry, activation time estimate and estimate reference block. Use the reviewed listed.txt and record its SHA-256 and address count in params.json. The recovery address and fee payers are compiled into the manifest. Contract checksums identify implementations reviewed for the permitted exit shapes.

The test tag enables fixture injection on local networks. The production manifest is always selected on columbus-5. Other chain IDs use the upstream app routes by default.
