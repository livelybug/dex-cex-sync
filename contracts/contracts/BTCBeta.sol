// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import "@openzeppelin/contracts/token/ERC20/ERC20.sol";
import "@openzeppelin/contracts/access/Ownable.sol";

/// @title BTC-Beta Test Token
/// @notice ERC20 token representing BTC on Sepolia testnet.
///         21 million supply cap matching real BTC.
contract BTCBeta is ERC20, Ownable {
    uint256 public constant MAX_SUPPLY = 21_000_000 * 10 ** 18;
    uint256 public totalMinted;

    error ExceedsMaxSupply(uint256 requested, uint256 available);

    constructor() ERC20("BTC-Beta", "BTCB") Ownable(msg.sender) {}

    function decimals() public pure override returns (uint8) {
        return 18;
    }

    /// @notice Mint new tokens. Restricted to owner.
    function mint(address to, uint256 amount) external onlyOwner {
        if (totalMinted + amount > MAX_SUPPLY) {
            revert ExceedsMaxSupply({
                requested: amount,
                available: MAX_SUPPLY - totalMinted
            });
        }
        totalMinted += amount;
        _mint(to, amount);
    }

    /// @notice Burn tokens from a specific address. For keeper use.
    function burn(address from, uint256 amount) external {
        _spendAllowance(from, msg.sender, amount);
        _burn(from, amount);
    }
}
