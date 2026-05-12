// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test, console} from "forge-std/Test.sol";
import {ETHBeta} from "../contracts/ETHBeta.sol";

contract ETHBetaTest is Test {
    ETHBeta public token;
    address public owner;
    address public alice;
    address public bob;

    function setUp() public {
        owner = address(this);
        token = new ETHBeta();
        alice = makeAddr("alice");
        bob = makeAddr("bob");
    }

    function testDeployment() public view {
        assertEq(token.name(), "ETH-Beta");
        assertEq(token.symbol(), "ETHB");
        assertEq(token.decimals(), 18);
        assertEq(token.owner(), owner);
        assertEq(token.totalSupply(), 0);
    }

    function testMintByOwner() public {
        uint256 amount = 1_000_000 * 10 ** 18;
        token.mint(alice, amount);
        assertEq(token.balanceOf(alice), amount);
        assertEq(token.totalSupply(), amount);
    }

    function testMintFailsForNonOwner() public {
        uint256 amount = 1_000_000 * 10 ** 18;
        vm.prank(alice);
        vm.expectRevert();
        token.mint(alice, amount);
    }

    function testNoSupplyCap() public {
        uint256 hugeAmount = 1_000_000_000 * 10 ** 18;
        token.mint(alice, hugeAmount);
        assertEq(token.balanceOf(alice), hugeAmount);

        uint256 moreAmount = 500_000_000 * 10 ** 18;
        token.mint(bob, moreAmount);
        assertEq(token.balanceOf(bob), moreAmount);
        assertEq(token.totalSupply(), hugeAmount + moreAmount);
    }

    function testTransfer() public {
        uint256 amount = 1000 * 10 ** 18;
        token.mint(alice, amount);

        vm.prank(alice);
        token.transfer(bob, 500 * 10 ** 18);

        assertEq(token.balanceOf(alice), 500 * 10 ** 18);
        assertEq(token.balanceOf(bob), 500 * 10 ** 18);
    }

    function testApproveAndTransferFrom() public {
        uint256 amount = 1000 * 10 ** 18;
        token.mint(alice, amount);

        vm.prank(alice);
        token.approve(bob, 300 * 10 ** 18);

        vm.prank(bob);
        token.transferFrom(alice, bob, 200 * 10 ** 18);

        assertEq(token.balanceOf(alice), 800 * 10 ** 18);
        assertEq(token.balanceOf(bob), 200 * 10 ** 18);
        assertEq(token.allowance(alice, bob), 100 * 10 ** 18);
    }

    function testBurnWithAllowance() public {
        uint256 amount = 1000 * 10 ** 18;
        token.mint(alice, amount);

        vm.prank(alice);
        token.approve(bob, 300 * 10 ** 18);

        vm.prank(bob);
        token.burn(alice, 200 * 10 ** 18);

        assertEq(token.balanceOf(alice), 800 * 10 ** 18);
        assertEq(token.totalSupply(), 800 * 10 ** 18);
    }
}
