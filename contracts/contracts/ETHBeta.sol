// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import "@openzeppelin/contracts/token/ERC20/ERC20.sol";
import "@openzeppelin/contracts/access/Ownable.sol";

/// @title ETH-Beta Test Token
/// @notice ERC20 token representing ETH on Sepolia testnet.
///         No supply cap.
contract ETHBeta is ERC20, Ownable {
    constructor() ERC20("ETH-Beta", "ETHB") Ownable(msg.sender) {}

    function decimals() public pure override returns (uint8) {
        return 18;
    }

    /// @notice Mint new tokens. Restricted to owner.
    function mint(address to, uint256 amount) external onlyOwner {
        _mint(to, amount);
    }

    /// @notice Burn tokens from a specific address. For keeper use.
    function burn(address from, uint256 amount) external {
        _spendAllowance(from, msg.sender, amount);
        _burn(from, amount);
    }
}
